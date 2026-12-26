package main

// 原生 NT 系统调用封装：不做路径重解析、不受 MAX_PATH 限制。
// 所有删除走 NtCreateFile(相对父目录句柄) + NtSetInformationFile(FileDispositionInformationEx)，
// 一次打开即可标记删除，避免 DeleteFileW 的多次往返与只读属性失败。

import (
	"strings"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	ntDelete    = 0x00010000
	ntReadAttrs = 0x00000080
	ntWriteData = 0x00000002
	ntSync      = 0x00100000
	ntListDir   = 0x00000001
	ntTraverse  = 0x00000020

	ntShareAll = 0x7 // READ | WRITE | DELETE

	ntFileOpen = 1

	optDirOnly      = 0x00000001
	optFileOnly     = 0x00000040
	optSyncNoAlert  = 0x00000020
	optBackupIntent = 0x00004000 // FILE_OPEN_FOR_BACKUP_INTENT（注意不是 0x00400000，那是 FILE_OPEN_NO_RECALL）
	optOpenReparse  = 0x00200000
	optWriteThrough = 0x00000002 // FILE_WRITE_THROUGH：写穿透，WriteFile 返回即已落盘
	optSequential   = 0x00000004 // FILE_SEQUENTIAL_ONLY

	objCaseInsensitive = 0x40

	// FILE_DISPOSITION_INFORMATION_EX.Flags（取值见 ntifs.h / FILE_DISPOSITION_FLAG_*，合法掩码 0x1F）
	dispDelete          = 0x00000001 // FILE_DISPOSITION_FLAG_DELETE
	dispPosixSemantics  = 0x00000002 // FILE_DISPOSITION_FLAG_POSIX_SEMANTICS
	dispForceImageCheck = 0x00000004 // FILE_DISPOSITION_FLAG_FORCE_IMAGE_SECTION_CHECK
	dispOnClose         = 0x00000008 // FILE_DISPOSITION_FLAG_ON_CLOSE
	dispIgnoreReadonly  = 0x00000010 // FILE_DISPOSITION_FLAG_IGNORE_READONLY_ATTRIBUTE

	fileDispositionInformation   = 13
	fileDispositionInformationEx = 64
	fileFullDirectoryInformation = 2
	fileStreamInformation       = 22 // FileStreamInformation（枚举备用数据流 ADS）
	statusBufferTooSmall        = 0xC0000023

	statusSuccess           = 0
	statusBufferOverflow    = 0x80000005
	statusNoMoreFiles       = 0x80000006
	statusInvalidInfoClass  = 0xC0000003
	statusNotImplemented    = 0xC0000002
	statusInvalidParameter  = 0xC000000D
	statusNoSuchFile        = 0xC000000F
	statusMoreEntries       = 0x00000105
	statusObjectNameNotFound = 0xC0000034
	statusAccessDenied      = 0xC0000022
	statusSharingViolation  = 0xC0000043
	statusDeletePending     = 0xC0000056
	statusPrivilegeNotHeld  = 0xC0000061
	statusFileIsADirectory  = 0xC00000BA
	statusNotSupported      = 0xC00000BB
	statusDirNotEmpty       = 0xC0000101
	statusNotADirectory     = 0xC0000103
	statusCannotDelete      = 0xC0000121
	statusFileDeleted       = 0xC0000123
	statusObjectNameInvalid = 0xC0000033
	statusObjectNameInvalid2 = 0xC0000033
)

var (
	ntdll                    = windows.NewLazySystemDLL("ntdll.dll")
	procNtCreateFile         = ntdll.NewProc("NtCreateFile")
	procNtSetInformationFile = ntdll.NewProc("NtSetInformationFile")
	procNtQueryDirectoryFile = ntdll.NewProc("NtQueryDirectoryFile")
	procNtQueryInformationFile = ntdll.NewProc("NtQueryInformationFile")
)

type unicodeString struct {
	Length        uint16
	MaximumLength uint16
	_             uint32
	Buffer        *uint16
}

type objectAttributes struct {
	Length                   uint32
	_                        uint32
	RootDirectory            uintptr
	ObjectName               *unicodeString
	Attributes               uint32
	_                        uint32
	SecurityDescriptor       uintptr
	SecurityQualityOfService uintptr
}

type ioStatusBlock struct {
	Status      uintptr
	Information uintptr
}

// fileFullDirInfo 对应 FILE_FULL_DIR_INFORMATION（x64）。
type fileFullDirInfo struct {
	NextEntryOffset uint32
	FileIndex       uint32
	CreationTime    int64
	LastAccessTime  int64
	LastWriteTime   int64
	ChangeTime      int64
	EndOfFile       int64
	AllocationSize  int64
	FileAttributes  uint32
	FileNameLength  uint32
	EaSize          uint32
	FileName        [1]uint16
}

// ntOpenRelative 以 parent 句柄为根打开子项；parent==0 时 name 为 NT 绝对路径（\??\C:\...）。
func ntOpenRelative(parent uintptr, name string, access, share, options uint32) (uintptr, uint32) {
	u, err := windows.UTF16FromString(name)
	if err != nil || len(u) < 1 {
		return 0, statusObjectNameInvalid
	}
	us := unicodeString{
		Length:        uint16((len(u) - 1) * 2),
		MaximumLength: uint16(len(u) * 2),
		Buffer:        &u[0],
	}
	oa := objectAttributes{
		Length:        uint32(unsafe.Sizeof(objectAttributes{})),
		RootDirectory: parent,
		ObjectName:    &us,
		Attributes:    objCaseInsensitive,
	}
	h, st := callNtCreateFile(&oa, access, share, options)
	if (options&optBackupIntent) != 0 && (st == statusPrivilegeNotHeld || st == statusInvalidParameter) {
		// 没有备份/还原特权时，退回不带 backup intent 的打开方式
		h, st = callNtCreateFile(&oa, access, share, options&^optBackupIntent)
	}
	return h, st
}

func callNtCreateFile(oa *objectAttributes, access, share, options uint32) (uintptr, uint32) {
	var h uintptr
	var iosb ioStatusBlock
	r, _, _ := procNtCreateFile.Call(
		uintptr(unsafe.Pointer(&h)),
		uintptr(access),
		uintptr(unsafe.Pointer(oa)),
		uintptr(unsafe.Pointer(&iosb)),
		0,                                      // AllocationSize
		uintptr(windows.FILE_ATTRIBUTE_NORMAL), // FileAttributes
		uintptr(share),
		uintptr(ntFileOpen),
		uintptr(options),
		0, // EaBuffer
		0, // EaLength
	)
	return h, uint32(r)
}

// ntOpenRelative16 与 ntOpenRelative 相同，但名字已是以 UTF-16 存储的切片（枚举结果直接复用，免去重复转码）。
func ntOpenRelative16(parent uintptr, name []uint16, access, share, options uint32) (uintptr, uint32) {
	if len(name) == 0 {
		return 0, statusObjectNameInvalid
	}
	us := unicodeString{
		Length:        uint16(len(name) * 2),
		MaximumLength: uint16(len(name) * 2),
		Buffer:        &name[0],
	}
	oa := objectAttributes{
		Length:        uint32(unsafe.Sizeof(objectAttributes{})),
		RootDirectory: parent,
		ObjectName:    &us,
		Attributes:    objCaseInsensitive,
	}
	h, st := callNtCreateFile(&oa, access, share, options)
	if (options&optBackupIntent) != 0 && (st == statusPrivilegeNotHeld || st == statusInvalidParameter) {
		h, st = callNtCreateFile(&oa, access, share, options&^optBackupIntent)
	}
	return h, st
}

// ntOpenAbs 打开 NT 绝对路径。
func ntOpenAbs(ntpath string, access, share, options uint32) (uintptr, uint32) {
	return ntOpenRelative(0, ntpath, access, share, options)
}

func ntClose(h uintptr) {
	if h != 0 {
		windows.CloseHandle(windows.Handle(h))
	}
}

// ntQueryDir 读取一批目录项；返回 NTSTATUS 与本次写入字节数。
func ntQueryDir(h uintptr, buf []byte, first bool) (uint32, int) {
	var iosb ioStatusBlock
	var firstFlag uintptr
	if first {
		firstFlag = 1
	}
	r, _, _ := procNtQueryDirectoryFile.Call(
		h,
		0,
		0,
		0,
		uintptr(unsafe.Pointer(&iosb)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		uintptr(fileFullDirectoryInformation),
		0, // ReturnSingleEntry
		0, // FileName
		firstFlag,
	)
	return uint32(r), int(iosb.Information)
}

// ntStreamEntry 是一个文件数据流（默认流 "::$DATA" 或命名流 ":Zone.Identifier:$DATA" 等）。
type ntStreamEntry struct {
	name string
	size int64
}

// ntQueryStreams 用 NtQueryInformationFile(FileStreamInformation) 列出句柄上的全部数据流。
func ntQueryStreams(h uintptr) []ntStreamEntry {
	sz := 4096
	for sz <= 1<<20 {
		buf := make([]byte, sz)
		var iosb ioStatusBlock
		r, _, _ := procNtQueryInformationFile.Call(
			h,
			uintptr(unsafe.Pointer(&iosb)),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(len(buf)),
			uintptr(fileStreamInformation),
		)
		st := uint32(r)
		if st == statusBufferOverflow || st == statusBufferTooSmall {
			sz *= 2
			continue
		}
		if st != statusSuccess {
			return nil
		}
		total := int(iosb.Information)
		var out []ntStreamEntry
		off := 0
		for off+24 <= total {
			next := *(*uint32)(unsafe.Pointer(&buf[off]))
			nlen := int(*(*uint32)(unsafe.Pointer(&buf[off+4]))) / 2
			fsize := *(*int64)(unsafe.Pointer(&buf[off+8]))
			if nlen <= 0 || off+24+nlen*2 > total {
				break
			}
			name := windows.UTF16ToString(unsafe.Slice((*uint16)(unsafe.Pointer(&buf[off+24])), nlen))
			out = append(out, ntStreamEntry{name: name, size: fsize})
			if next == 0 || next < 24 {
				break
			}
			off += int(next)
		}
		return out
	}
	return nil
}

// ntSetDispositionRaw 对已打开句柄设置删除标记。
// class 64（FileDispositionInformationEx）的入参是 4 字节 Flags；class 13（FileDispositionInformation）是 1 字节 BOOLEAN。
func ntSetDispositionRaw(h uintptr, flags uint32, class uint32) uint32 {
	var iosb ioStatusBlock
	info := [2]uint32{flags, 0}
	length := uintptr(4)
	if class == fileDispositionInformation {
		length = 1
	}
	r, _, _ := procNtSetInformationFile.Call(
		h,
		uintptr(unsafe.Pointer(&iosb)),
		uintptr(unsafe.Pointer(&info[0])),
		length,
		uintptr(class),
	)
	return uint32(r)
}

// ntSetDisposition 按能力从强到弱尝试删除标记。
// 合法 Flags 只有 5 位：DELETE(0x1) POSIX(0x2) FORCE_IMAGE_SECTION_CHECK(0x4) ON_CLOSE(0x8) IGNORE_READONLY(0x10)，
// 多出的位会被 Windows 以 STATUS_INVALID_PARAMETER 拒绝，因此只能在这 5 位里组合：
//   L1 0x13 = DELETE|POSIX|IGNORE_READONLY          （最实用：忽略只读 + 立刻删除）
//   L2 0x17 = DELETE|POSIX|FORCE_IMAGE_SECTION_CHECK|IGNORE_READONLY（额外强制对映射镜像做检查）
//   L3 0x03 = DELETE|POSIX
//   L4 0x01 = DELETE（旧式关闭时删除）
//   L5 class 13 FileDispositionInformation（最老的系统）
// 当前系统实际支持的最强档位缓存在 dispLevel 里，避免每次都从最强档重试。
var dispLevel atomic.Int32 // 1..5

func ntSetDisposition(h uintptr, isDir bool) uint32 {
	attempts := []struct {
		flags uint32
		class uint32
	}{
		{dispDelete | dispPosixSemantics | dispIgnoreReadonly, fileDispositionInformationEx},
		{dispDelete | dispPosixSemantics | dispForceImageCheck | dispIgnoreReadonly, fileDispositionInformationEx},
		{dispDelete | dispPosixSemantics, fileDispositionInformationEx},
		{dispDelete, fileDispositionInformationEx},
		{dispDelete, fileDispositionInformation},
	}
	start := int(dispLevel.Load())
	if start < 1 || start > len(attempts) {
		start = 1
	}
	last := uint32(statusInvalidInfoClass)
	for i := start; i <= len(attempts); i++ {
		at := attempts[i-1]
		st := ntSetDispositionRaw(h, at.flags, at.class)
		if st == statusSuccess {
			if int32(i) != dispLevel.Load() {
				dispLevel.Store(int32(i))
			}
			return statusSuccess
		}
		last = st
		switch st {
		case statusInvalidInfoClass, statusNotSupported, statusInvalidParameter, statusNotImplemented, statusCannotDelete:
			// 该档位不被支持 / 镜像节区受限：换下一档再试
			continue
		default:
			return st
		}
	}
	return last
}

// ntPathOf 把普通 Win32 绝对路径转成 NT 路径（\??\C:\... 或 \??\UNC\server\share\...）。
func ntPathOf(p string) string {
	if strings.HasPrefix(p, `\??\`) {
		return p
	}
	if strings.HasPrefix(p, `\\?\`) {
		p = p[4:]
	}
	if strings.HasPrefix(p, `\\.\`) {
		return `\??\` + p[4:]
	}
	if strings.HasPrefix(p, `\\`) {
		return `\??\UNC\` + p[2:]
	}
	return `\??\` + p
}

// extPathOf 返回 Win32 扩展长度路径（\\?\...），用于兼容性回退调用。
func extPathOf(p string) string {
	if strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `\\.\`) {
		return p
	}
	if strings.HasPrefix(p, `\\`) {
		return `\\?\UNC\` + p[2:]
	}
	return `\\?\` + p
}

// plainPathOf 去掉扩展前缀（SetNamedSecurityInfoW 等 API 不接受 \\?\）。
func plainPathOf(p string) string {
	if strings.HasPrefix(p, `\\?\UNC\`) {
		return `\\` + p[8:]
	}
	if strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `\\.\`) {
		return p[4:]
	}
	return p
}