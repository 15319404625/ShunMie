package main

// 安装 / 卸载：自复制到程序目录、右键菜单、开始菜单快捷方式、应用与功能卸载项。

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var noKillLockers bool

var (
	pSHGetFolderPathW   = shell32.NewProc("SHGetFolderPathW")
	pCreateProcessW     = kernel32.NewProc("CreateProcessW")
	pMoveFileExW2       = kernel32.NewProc("MoveFileExW")
	pGetFileAttributesW = kernel32.NewProc("GetFileAttributesW")
)

const (
	csidlProgramData  = 0x0026
	csidlPrograms     = 0x0002
	moveFileDelayUntilReboot = 0x4
	createNoWindow    = 0x08000000
	shcneAssocChanged = 0x08000000
)

func defaultInstallDir(dir string) string {
	if dir != "" {
		return filepath.Clean(dir)
	}
	pf := os.Getenv("ProgramFiles")
	if pf == "" {
		pf = `C:\Program Files`
	}
	return filepath.Join(pf, appKey)
}

func exeSelfPath() string {
	p, err := os.Executable()
	if err != nil {
		return ""
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return p
}

func samePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func dirWritable(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".sm_test_*")
	if err != nil {
		return err
	}
	name := f.Name()
	f.Close()
	os.Remove(name)
	return nil
}

func copySelf(dst string) error {
	src := exeSelfPath()
	if src == "" {
		return fmt.Errorf("无法确定当前程序路径")
	}
	if samePath(src, dst) {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	// 先写临时文件再替换，避免半截文件
	tmp := dst + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	buf := make([]byte, 1<<20)
	var written int64
	for {
		n, er := in.Read(buf)
		if n > 0 {
			if _, ew := out.Write(buf[:n]); ew != nil {
				out.Close()
				os.Remove(tmp)
				return ew
			}
			written += int64(n)
		}
		if er != nil {
			break
		}
	}
	out.Close()
	if written != st.Size() {
		os.Remove(tmp)
		return fmt.Errorf("复制不完整（%d/%d 字节）", written, st.Size())
	}
	if err := os.Rename(tmp, dst); err != nil {
		// 目标被占用时尝试直接覆盖
		if ew := os.WriteFile(dst, mustReadFile(tmp), 0o755); ew != nil {
			os.Remove(tmp)
			return fmt.Errorf("无法写入 %s：%v", dst, ew)
		}
		os.Remove(tmp)
	}
	return nil
}

func mustReadFile(p string) []byte {
	b, _ := os.ReadFile(p)
	return b
}

type installOpts struct {
	dir       string
	menu      bool
	startMenu bool
	uninstall bool
}

type installReport struct {
	ExePath   string
	MenuOK    bool
	StartOK   bool
	UninstOK  bool
	Warnings  []string
}

func writeShellVerb(root registry.Key, classPath, exe string) error {
	k, _, err := registry.CreateKey(root, classPath+`\shell\ShunMie`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.SetStringValue("", appDisplay); err != nil {
		return err
	}
	k.SetStringValue("Icon", exe+",0")
	k.SetStringValue("MultiSelectModel", "Document")
	k.SetStringValue("Position", "Top")
	ck, _, err := registry.CreateKey(root, classPath+`\shell\ShunMie\command`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer ck.Close()
	return ck.SetStringValue("", `"`+exe+`" --delete "%1"`)
}

func removeShellVerb(root registry.Key, classPath string) {
	registry.DeleteKey(root, classPath+`\shell\ShunMie\command`)
	registry.DeleteKey(root, classPath+`\shell\ShunMie`)
}

func writeUninstallKey(exe, dir string, sizeKB uint32) error {
	const base = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\` + appKey
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, base, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	k.SetStringValue("DisplayName", appDisplay)
	k.SetStringValue("DisplayVersion", appVersion)
	k.SetStringValue("Publisher", appPublisher)
	k.SetStringValue("DisplayIcon", exe+",0")
	k.SetStringValue("InstallLocation", dir)
	k.SetStringValue("UninstallString", `"`+exe+`" --uninstall`)
	k.SetStringValue("QuietUninstallString", `"`+exe+`" --uninstall --silent`)
	k.SetStringValue("InstallDate", time.Now().Format("20060102"))
	k.SetStringValue("Comments", appTagline+" 的 Windows 文件/文件夹删除器")
	k.SetDWordValue("EstimatedSize", sizeKB)
	k.SetDWordValue("NoModify", 1)
	k.SetDWordValue("NoRepair", 1)
	k.SetDWordValue("NoElevateOnModify", 1)
	return nil
}

func removeUninstallKey() {
	registry.DeleteKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\`+appKey)
}

// ---- 快捷方式（IShellLinkW + IPersistFile）----

var (
	clsidShellLink  = windows.GUID{Data1: 0x00021401, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIShellLinkW  = windows.GUID{Data1: 0x000214F9, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIPersistFile = windows.GUID{Data1: 0x0000010B, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
)

func comCall(obj uintptr, idx int, args ...uintptr) uintptr {
	r, _, _ := comCall2(obj, idx, args...)
	return r
}

func comCall2(obj uintptr, idx int, args ...uintptr) (uintptr, uintptr, error) {
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	fn := *(*uintptr)(unsafe.Pointer(vtbl + uintptr(idx)*unsafe.Sizeof(uintptr(0))))
	var a [8]uintptr
	a[0] = obj
	for i, v := range args {
		if i < 7 {
			a[i+1] = v
		}
	}
	r, _, e := syscall.SyscallN(fn, a[:len(args)+1]...)
	return r, 0, e
}

func createShortcut(lnk, target, args, desc, icon string) error {
	pCoInitializeEx.Call(0, 2) // COINIT_APARTMENTTHREADED，已初始化则忽略
	var psl uintptr
	hr, _, _ := pCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidShellLink)), 0, 1, // CLSCTX_INPROC_SERVER
		uintptr(unsafe.Pointer(&iidIShellLinkW)), uintptr(unsafe.Pointer(&psl)))
	if hr != 0 || psl == 0 {
		return fmt.Errorf("CoCreateInstance 失败: 0x%x", hr)
	}
	defer comCall(psl, 2) // Release
	if r := comCall(psl, 20, uintptr(unsafe.Pointer(mustUTF16(target)))); r != 0 {
		return fmt.Errorf("SetPath 失败: 0x%x", r)
	}
	if args != "" {
		comCall(psl, 11, uintptr(unsafe.Pointer(mustUTF16(args))))
	}
	wdir := filepath.Dir(target)
	comCall(psl, 9, uintptr(unsafe.Pointer(mustUTF16(wdir))))
	comCall(psl, 7, uintptr(unsafe.Pointer(mustUTF16(desc))))
	if icon != "" {
		comCall(psl, 17, uintptr(unsafe.Pointer(mustUTF16(icon))), 0)
	}
	var ppf uintptr
	hr, _, _ = comCall2(psl, 0, uintptr(unsafe.Pointer(&iidIPersistFile)), uintptr(unsafe.Pointer(&ppf)))
	if hr != 0 || ppf == 0 {
		return fmt.Errorf("QueryInterface(IPersistFile) 失败: 0x%x", hr)
	}
	defer comCall(ppf, 2)
	r := comCall(ppf, 6, uintptr(unsafe.Pointer(mustUTF16(lnk))), 1) // Save(path, TRUE)
	if r != 0 {
		return fmt.Errorf("保存快捷方式失败: 0x%x", r)
	}
	return nil
}

func shellFolderPath(csidl uint32) string {
	buf := make([]uint16, 260)
	r, _, _ := pSHGetFolderPathW.Call(0, uintptr(csidl), 0, 0, uintptr(unsafe.Pointer(&buf[0])))
	if r != 0 {
		return ""
	}
	return windows.UTF16ToString(buf)
}

func dirUsable(p string) bool {
 if p == "" { return false }
 if st, err := os.Stat(p); err != nil || !st.IsDir() { return false }
 probe := filepath.Join(p, ".sm_probe")
 f, err := os.Create(probe)
 if err != nil { return false }
 f.Close()
 os.Remove(probe)
 return true
}

func startMenuDir() string {
 // 优先所有用户开始菜单（CSIDL_COMMON_PROGRAMS），写不进再退回当前用户
 var cands []string
 if p := shellFolderPath(0x0017); p != "" {
  cands = append(cands, p)
 }
 if pd := os.Getenv("ProgramData"); pd != "" {
  cands = append(cands, filepath.Join(pd, `Microsoft\Windows\Start Menu\Programs`))
 }
 if ad := os.Getenv("APPDATA"); ad != "" {
  cands = append(cands, filepath.Join(ad, `Microsoft\Windows\Start Menu\Programs`))
 }
 for _, c := range cands {
  if dirUsable(c) {
   return c
  }
 }
 return ""
}

func shortcutNames(dir string) (main, uninst string) {
	main = filepath.Join(dir, appName+".lnk")
	uninst = filepath.Join(dir, "卸载"+appName+".lnk")
	return
}

func doInstall(o installOpts) (*installReport, error) {
	if o.dir == "" {
		o.dir = defaultInstallDir("")
	}
	o.dir = filepath.Clean(o.dir)
	rep := &installReport{}
	if err := dirWritable(o.dir); err != nil {
		return rep, fmt.Errorf("安装目录不可写：%s\n%v", o.dir, err)
	}
	exe := filepath.Join(o.dir, appExeName)
	if err := copySelf(exe); err != nil {
		return rep, err
	}
	rep.ExePath = exe

	if o.menu {
		e1 := writeShellVerb(registry.LOCAL_MACHINE, `Software\Classes\*`, exe)
		e2 := writeShellVerb(registry.LOCAL_MACHINE, `Software\Classes\Directory`, exe)
		if e1 != nil && e2 != nil {
			rep.Warnings = append(rep.Warnings, "右键菜单写入失败："+e1.Error())
		} else {
			rep.MenuOK = true
		}
	}

	if o.startMenu {
		if sd := startMenuDir(); sd != "" {
			mainLnk, unLnk := shortcutNames(sd)
			e1 := createShortcut(mainLnk, exe, "", appDisplay+" — "+appTagline, exe)
			e2 := createShortcut(unLnk, exe, "--uninstall", "卸载 "+appDisplay, exe)
			if e1 == nil {
				rep.StartOK = true
			} else {
				rep.Warnings = append(rep.Warnings, "开始菜单快捷方式创建失败（"+sd+"）："+e1.Error())
			}
			if e2 != nil {
				rep.Warnings = append(rep.Warnings, "卸载快捷方式创建失败："+e2.Error())
			}
		} else {
			rep.Warnings = append(rep.Warnings, "未找到开始菜单目录")
		}
	}

	if o.uninstall {
		var sizeKB uint32 = 1800
		if st, err := os.Stat(exe); err == nil && st.Size() > 0 {
			sizeKB = uint32((st.Size() + 1023) / 1024)
		}
		if err := writeUninstallKey(exe, o.dir, sizeKB); err != nil {
			rep.Warnings = append(rep.Warnings, "卸载项写入失败："+err.Error())
		} else {
			rep.UninstOK = true
		}
	}

	// 记住安装位置与选项，便于卸载与界面显示
	if k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\ShunMie`, registry.SET_VALUE); err == nil {
		k.SetStringValue("InstallDir", o.dir)
		k.SetDWordValue("OptMenu", boolDword(o.menu))
		k.SetDWordValue("OptStart", boolDword(o.startMenu))
		k.SetDWordValue("OptUninstall", boolDword(o.uninstall))
		k.Close()
	}
	pSHChangeNotify.Call(shcneAssocChanged, 0, 0, 0)
	return rep, nil
}

func doUninstall() (removedDir string, errs []string) {
	installed := installedDir()
	removedDir = installed

	// 1) 注册表项
	removeShellVerb(registry.LOCAL_MACHINE, `Software\Classes\*`)
	removeShellVerb(registry.LOCAL_MACHINE, `Software\Classes\Directory`)
	removeShellVerb(registry.CURRENT_USER, `Software\Classes\*`)
	removeShellVerb(registry.CURRENT_USER, `Software\Classes\Directory`)
	removeUninstallKey()

	// 2) 快捷方式（所有用户 + 当前用户都清）
	dirs := []string{}
	if p := shellFolderPath(0x0017); p != "" {
		dirs = append(dirs, p)
	}
	if pd := shellFolderPath(csidlProgramData); pd != "" {
		dirs = append(dirs, filepath.Join(pd, `Microsoft\Windows\Start Menu\Programs`))
	}
	if ad := os.Getenv("APPDATA"); ad != "" {
		dirs = append(dirs, filepath.Join(ad, `Microsoft\Windows\Start Menu\Programs`))
	}
	seenDir := map[string]bool{}
	for _, d := range dirs {
		d = strings.ToLower(filepath.Clean(d))
		if seenDir[d] {
			continue
		}
		seenDir[d] = true
		mainLnk, unLnk := shortcutNames(d)
		os.Remove(mainLnk)
		os.Remove(unLnk)
	}

	// 3) 文件
	self := exeSelfPath()
	if installed != "" {
		exe := filepath.Join(installed, appExeName)
		if samePath(self, exe) {
			// 正在从安装目录运行：延迟自删
			scheduleSelfDelete(exe, installed)
		} else {
			os.Remove(exe)
			os.Remove(filepath.Join(installed, appExeName+".new"))
			if err := os.Remove(installed); err != nil {
				errs = append(errs, fmt.Sprintf("安装目录未清空：%v", err))
			}
		}
	}
	registry.DeleteKey(registry.CURRENT_USER, `Software\ShunMie\InstallDir`)
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\ShunMie`, registry.SET_VALUE)
	if err == nil {
		k.DeleteValue("InstallDir")
		k.Close()
	}
	pSHChangeNotify.Call(shcneAssocChanged, 0, 0, 0)
	return
}

func installedDir() string {
	if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\ShunMie`, registry.QUERY_VALUE); err == nil {
		if v, _, err := k.GetStringValue("InstallDir"); err == nil && v != "" {
			k.Close()
			return v
		}
		k.Close()
	}
	// 退而求其次：当前 exe 所在目录（若其中含有同名程序且不在临时目录）
	if self := exeSelfPath(); self != "" {
		d := filepath.Dir(self)
		if pf := os.Getenv("ProgramFiles"); pf != "" && strings.HasPrefix(strings.ToLower(d), strings.ToLower(filepath.Clean(pf))) {
			return d
		}
	}
	return defaultInstallDir("")
}

func scheduleSelfDelete(exe, dir string) {
	// 先把自身安排到重启删除（保证即使 cmd 未能执行也会被清掉）
	pMoveFileExW2.Call(uintptr(unsafe.Pointer(mustUTF16(exe))), 0, moveFileDelayUntilReboot)
	cmd := os.Getenv("COMSPEC")
	if cmd == "" {
		cmd = `C:\Windows\System32\cmd.exe`
	}
	line := fmt.Sprintf(`"%s" /d /c ping -n 3 127.0.0.1 >nul & del /f /q "%s" & rmdir "%s"`, cmd, exe, dir)
	runDetached(line)
}

type startupInfoW struct {
	cb            uint32
	lpReserved    uintptr
	lpDesktop     uintptr
	lpTitle       uintptr
	dwX           uint32
	dwY           uint32
	dwXSize       uint32
	dwYSize       uint32
	dwXCountChars uint32
	dwYCountChars uint32
	dwFillAttr    uint32
	dwFlags       uint32
	wShowWindow   uint16
	cbReserved2   uint16
	lpReserved2   uintptr
	hStdInput     uintptr
	hStdOutput    uintptr
	hStdError     uintptr
}

type processInfoW struct {
	hProcess    uintptr
	hThread     uintptr
	dwProcessId uint32
	dwThreadId  uint32
}

func runDetached(cmdline string) {
	si := startupInfoW{cb: uint32(unsafe.Sizeof(startupInfoW{}))}
	var pi processInfoW
	cl := mustUTF16(cmdline)
	r, _, _ := pCreateProcessW.Call(0, uintptr(unsafe.Pointer(cl)), 0, 0, 0, createNoWindow, 0, 0, uintptr(unsafe.Pointer(&si)), uintptr(unsafe.Pointer(&pi)))
	if r != 0 {
		if pi.hThread != 0 {
			windows.CloseHandle(windows.Handle(pi.hThread))
		}
		if pi.hProcess != 0 {
			windows.CloseHandle(windows.Handle(pi.hProcess))
		}
	}
}

func consoleOut() *os.File {
	out := openConsole()
	if out == nil {
		out, _ = os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	}
	return out
}

func runInstallCLI(dir string, silent bool) int {
	out := consoleOut()
	if !isElevated() {
		msg := "安装需要管理员权限。\n\n请右键本程序 →「以管理员身份运行」，或重新运行安装。"
		if !silent {
			pMessageBoxW.Call(0, uintptr(unsafe.Pointer(mustUTF16(msg))), uintptr(unsafe.Pointer(mustUTF16(appName+" · 安装"))), mbOK|mbIconWarning)
		}
		fmt.Fprintln(out, "[失败] "+strings.ReplaceAll(msg, "\n", " "))
		return 5
	}
	o := installOpts{dir: defaultInstallDir(dir), menu: !cli.noMenus, startMenu: !cli.noShortcut, uninstall: true}
	rep, err := doInstall(o)
	if err != nil {
		if !silent {
			pMessageBoxW.Call(0, uintptr(unsafe.Pointer(mustUTF16("安装失败：\n\n"+err.Error()))), uintptr(unsafe.Pointer(mustUTF16(appName+" · 安装"))), mbOK|mbIconError)
		}
		fmt.Fprintln(out, "[失败] 安装失败："+err.Error())
		return 5
	}
	lines := []string{
		appDisplay + " " + appVersion + " 安装完成",
		"安装位置：" + rep.ExePath,
		"右键菜单：" + yesNo(rep.MenuOK),
		"开始菜单：" + yesNo(rep.StartOK),
		"卸载入口：" + yesNo(rep.UninstOK),
	}
	for _, w := range rep.Warnings {
		lines = append(lines, "提示："+w)
	}
	text := strings.Join(lines, "\n")
	fmt.Fprintln(out, text)
	if !silent {
		pMessageBoxW.Call(0, uintptr(unsafe.Pointer(mustUTF16(text))), uintptr(unsafe.Pointer(mustUTF16(appName+" · 安装完成"))), mbOK|mbIconInfo)
	}
	return 0
}

func runUninstallCLI(silent bool) int {
	out := consoleOut()
	dir, errs := doUninstall()
	var msg string
	if len(errs) > 0 {
		msg = appDisplay + " 已卸载（部分残留将在重启后清理）\n" + strings.Join(errs, "\n")
	} else {
		msg = appDisplay + " 已卸载，右键菜单、开始菜单与卸载入口均已移除。"
	}
	fmt.Fprintln(out, msg)
	if !silent {
		pMessageBoxW.Call(0, uintptr(unsafe.Pointer(mustUTF16(msg))), uintptr(unsafe.Pointer(mustUTF16(appName+" · 卸载"))), mbOK|mbIconInfo)
	}
	_ = dir
	return 0
}

func yesNo(b bool) string {
	if b {
		return "已添加"
	}
	return "未添加"
}

// ---- 界面内安装 ----

func (a *App) doInstall() {
	if !isElevated() {
		hint := "写入系统目录与注册表需要管理员权限。\n\n请关闭程序，右键 ShunMie.exe →「以管理员身份运行」后再安装。"
		pMessageBoxW.Call(a.hwnd, uintptr(unsafe.Pointer(mustUTF16(hint))), uintptr(unsafe.Pointer(mustUTF16(appName+" · 需要管理员权限"))), mbOK|mbIconWarning)
		return
	}
	o := installOpts{dir: defaultInstallDir(a.installDir), menu: a.optMenu, startMenu: a.optStart, uninstall: a.optUninstall}
	rep, err := doInstall(o)
	if err != nil {
		txt := "安装失败：\n\n" + err.Error()
		pMessageBoxW.Call(a.hwnd, uintptr(unsafe.Pointer(mustUTF16(txt))), uintptr(unsafe.Pointer(mustUTF16(appName+" · 安装"))), mbOK|mbIconError)
		return
	}
	a.installDir = o.dir
	a.installErr = ""
	a.state = stInstalled
	if len(rep.Warnings) > 0 {
		txt := "安装基本完成，但有提示：\n\n" + strings.Join(rep.Warnings, "\n")
		pMessageBoxW.Call(a.hwnd, uintptr(unsafe.Pointer(mustUTF16(txt))), uintptr(unsafe.Pointer(mustUTF16(appName+" · 提示"))), mbOK|mbIconInfo)
	}
	_ = formHint
}

const formHint = ""