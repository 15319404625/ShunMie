package main

// 强力能力：令牌特权、夺取所有权、结束占用进程、重启后删除、状态码中文解释。

import (
	"fmt"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	advapi32                     = windows.NewLazySystemDLL("advapi32.dll")
	procSetNamedSecurityInfoW    = advapi32.NewProc("SetNamedSecurityInfoW")
	rstrtmgr                     = windows.NewLazySystemDLL("rstrtmgr.dll")
	procRmStartSession           = rstrtmgr.NewProc("RmStartSession")
	procRmRegisterResources      = rstrtmgr.NewProc("RmRegisterResources")
	procRmGetList                = rstrtmgr.NewProc("RmGetList")
	procRmEndSession             = rstrtmgr.NewProc("RmEndSession")
	kernel32                     = windows.NewLazySystemDLL("kernel32.dll")
	procQueryFullProcessImageNameW = kernel32.NewProc("QueryFullProcessImageNameW")
)

const (
	seFileObject              = 1
	ownerSecurityInformation  = 0x00000001
	daclSecurityInformation   = 0x00000004
)

// enablePrivileges 启用备份/还原/夺取所有权/调试等特权，让受限 ACL 的文件也能被打开删除。
// 失败不致命：没有管理员权限时只是少了几项兜底能力。
func enablePrivileges() {
	var tok windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &tok); err != nil {
		return
	}
	defer tok.Close()
	for _, n := range []string{
		"SeBackupPrivilege", "SeRestorePrivilege", "SeTakeOwnershipPrivilege",
		"SeDebugPrivilege", "SeCreateGlobalPrivilege", "SeSecurityPrivilege",
	} {
		p, err := windows.UTF16PtrFromString(n)
		if err != nil {
			continue
		}
		var luid windows.LUID
		if windows.LookupPrivilegeValue(nil, p, &luid) != nil {
			continue
		}
		tp := windows.Tokenprivileges{PrivilegeCount: 1}
		tp.Privileges[0].Luid = luid
		tp.Privileges[0].Attributes = windows.SE_PRIVILEGE_ENABLED
		windows.AdjustTokenPrivileges(tok, false, &tp, 0, nil, nil)
	}
}

func isElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// currentUserSID 返回当前进程令牌里的用户 SID（独立拷贝，调用方 free 不需要）。
func currentUserSID() *windows.SID {
	var tok windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &tok); err != nil {
		return nil
	}
	defer tok.Close()
	var n uint32
	windows.GetTokenInformation(tok, windows.TokenUser, nil, 0, &n)
	if n == 0 {
		return nil
	}
	buf := make([]byte, n)
	if err := windows.GetTokenInformation(tok, windows.TokenUser, &buf[0], n, &n); err != nil {
		return nil
	}
	tu := (*windows.Tokenuser)(unsafe.Pointer(&buf[0]))
	if tu.User.Sid == nil {
		return nil
	}
	l := windows.GetLengthSid(tu.User.Sid)
	if l == 0 {
		return nil
	}
	dst := make([]byte, l)
	if err := windows.CopySid(uint32(l), (*windows.SID)(unsafe.Pointer(&dst[0])), tu.User.Sid); err != nil {
		return nil
	}
	return (*windows.SID)(unsafe.Pointer(&dst[0]))
}

// setOwnerAndDacl 把文件/目录所有者改为当前用户，并把 DACL 置空（完全放行），
// 之后重启进程令牌的备份/还原特权也失效时依然能删除。
func setOwnerAndDacl(path string) bool {
	sid := currentUserSID()
	if sid == nil {
		return false
	}
	plain := plainPathOf(path)
	p, err := windows.UTF16PtrFromString(plain)
	if err != nil {
		return false
	}
	ok := false
	r1, _, _ := procSetNamedSecurityInfoW.Call(
		uintptr(unsafe.Pointer(p)), seFileObject, ownerSecurityInformation,
		uintptr(unsafe.Pointer(sid)), 0, 0, 0)
	if r1 == 0 {
		ok = true
		// NULL DACL：允许所有人完全访问
		r2, _, _ := procSetNamedSecurityInfoW.Call(
			uintptr(unsafe.Pointer(p)), seFileObject, daclSecurityInformation,
			0, 0, 0, 0)
		if r2 != 0 {
			// 部分情况下只改所有者已足够（所有者隐式拥有 WRITE_DAC）
			_ = r2
		}
	}
	return ok
}

// clearAttributes 清除只读/隐藏/系统等属性（对目录同样有效）。
func clearAttributes(path string) bool {
	p, err := windows.UTF16PtrFromString(extPathOf(path))
	if err != nil {
		return false
	}
	return windows.SetFileAttributes(p, windows.FILE_ATTRIBUTE_NORMAL) == nil
}

// scheduleDeleteOnReboot 通过 PendingFileRenameOperations 安排重启后删除（需管理员）。
func scheduleDeleteOnReboot(path string) bool {
	use := path
	if len(use) < 240 {
		use = plainPathOf(use)
	} else {
		use = extPathOf(use)
	}
	p, err := windows.UTF16PtrFromString(use)
	if err != nil {
		return false
	}
	return windows.MoveFileEx(p, nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT) == nil
}

type rmUniqueProcess struct {
	PID            uint32
	StartTimeLow   uint32
	StartTimeHigh  uint32
}

type rmProcessInfo struct {
	Process          rmUniqueProcess
	AppName          [257]uint16
	ServiceShortName [64]uint16
	ApplicationType  uint32
	AppStatus        uint32
	TSSessionID      uint32
	Restartable      int32
}

// findLockers 使用重启管理器（Restart Manager）找出占用该文件的进程 PID。
func findLockers(path string) []uint32 {
	if rstrtmgr.Load() != nil {
		return nil
	}
	var session uint32
	var key [64]uint16
	if r, _, _ := procRmStartSession.Call(uintptr(unsafe.Pointer(&session)), 0, uintptr(unsafe.Pointer(&key[0]))); r != 0 {
		return nil
	}
	defer procRmEndSession.Call(uintptr(session))
	fp, err := windows.UTF16PtrFromString(plainPathOf(path))
	if err != nil {
		return nil
	}
	files := []*uint16{fp}
	if r, _, _ := procRmRegisterResources.Call(uintptr(session), 1, uintptr(unsafe.Pointer(&files[0])), 0, 0, 0, 0); r != 0 {
		return nil
	}
	var needed, count, reasons uint32
	procRmGetList.Call(uintptr(session), uintptr(unsafe.Pointer(&needed)), uintptr(unsafe.Pointer(&count)), 0, uintptr(unsafe.Pointer(&reasons)))
	if needed == 0 {
		return nil
	}
	if needed > 128 {
		needed = 128
	}
	infos := make([]rmProcessInfo, needed)
	count = needed
	r, _, _ := procRmGetList.Call(uintptr(session), uintptr(unsafe.Pointer(&needed)), uintptr(unsafe.Pointer(&count)),
		uintptr(unsafe.Pointer(&infos[0])), uintptr(unsafe.Pointer(&reasons)))
	if r != 0 {
		return nil
	}
	pids := make([]uint32, 0, count)
	for i := 0; i < int(count) && i < len(infos); i++ {
		if infos[i].Process.PID != 0 {
			pids = append(pids, infos[i].Process.PID)
		}
	}
	return pids
}

var criticalProcs = map[string]bool{
	"system": true, "registry": true, "memory compression": true, "secure system": true,
	"smss.exe": true, "csrss.exe": true, "wininit.exe": true, "winlogon.exe": true,
	"services.exe": true, "lsass.exe": true, "lsaiso.exe": true, "fontdrvhost.exe": true,
	"dwm.exe": true, "sihost.exe": true, "msmpeng.exe": true, "nissrv.exe": true,
}

func processImageBase(pid uint32) string {
	h, err := windows.OpenProcess(0x1000 /*PROCESS_QUERY_LIMITED_INFORMATION*/, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 520)
	n := uint32(len(buf))
	r, _, _ := procQueryFullProcessImageNameW.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
	if r == 0 || n == 0 {
		return ""
	}
	s := windows.UTF16ToString(buf[:n])
	if i := strings.LastIndexByte(s, '\\'); i >= 0 {
		s = s[i+1:]
	}
	return strings.ToLower(s)
}

// killLockers 结束占用该文件的进程；返回结束的进程数。
// 系统关键进程（csrss/lsass 等）永不结束，避免把系统搞崩。
func killLockers(path string) int {
	if noKillLockers {
		return 0
	}
	pids := findLockers(path)
	if len(pids) == 0 {
		return 0
	}
	me := windows.GetCurrentProcessId()
	killed := 0
	for _, pid := range pids {
		if pid == 0 || pid == 4 || pid == me {
			continue
		}
		name := processImageBase(pid)
		if name == "" || criticalProcs[name] {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		if err != nil {
			continue
		}
		ok := windows.TerminateProcess(h, 1) == nil
		windows.CloseHandle(h)
		if ok {
			killed++
		}
	}
	return killed
}

// ntStatusText 把 NTSTATUS 翻成人话。
func ntStatusText(st uint32) string {
	switch st {
	case statusSuccess:
		return "成功"
	case statusAccessDenied:
		return "拒绝访问（权限不足或被独占占用）"
	case statusSharingViolation:
		return "文件正被其他程序占用"
	case statusDeletePending:
		return "文件已被标记为待删除"
	case statusDirNotEmpty:
		return "目录不为空（含未能删除的项目）"
	case statusCannotDelete:
		return "文件正在运行或被内存映射"
	case statusNoSuchFile, statusObjectNameNotFound:
		return "路径不存在"
	case statusNotSupported:
		return "当前系统不支持该操作"
	case statusFileIsADirectory:
		return "目标是目录"
	case statusNotADirectory:
		return "目标不是目录"
	case statusPrivilegeNotHeld:
		return "缺少所需权限（请以管理员运行）"
	case statusInvalidParameter:
		return "参数错误"
	case statusInvalidInfoClass:
		return "系统不支持该删除方式"
	case statusObjectNameInvalid:
		return "文件名无效"
	case statusFileDeleted:
		return "文件已被删除"
	}
	return fmt.Sprintf("错误码 0x%08X", st)
}

// 确保 syscall 被引用（部分平台下 windows 包构建需要）
var _ = syscall.Errno(0)