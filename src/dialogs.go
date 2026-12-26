package main

// 系统对话框：多选文件、选择文件夹、剪贴板文本读取。

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

type openFileNameW struct {
	lStructSize       uint32
	hwndOwner         uintptr
	hInstance         uintptr
	lpstrFilter       *uint16
	lpstrCustomFilter *uint16
	nMaxCustFilter    uint32
	nFilterIndex      uint32
	lpstrFile         *uint16
	nMaxFile          uint32
	lpstrFileTitle    *uint16
	nMaxFileTitle     uint32
	lpstrInitialDir   *uint16
	lpstrTitle        *uint16
	flags             uint32
	nFileOffset       uint16
	nFileExtension    uint16
	lpstrDefExt       *uint16
	lCustData         uintptr
	lpfnHook          uintptr
	lpTemplateName    *uint16
	pvReserved        uintptr
	dwReserved        uint32
	flagsEx           uint32
}

// pickFiles 弹出系统多选对话框，返回选中的完整路径。
func pickFiles(owner uintptr) []string {
	buf := make([]uint16, 65536)
	ofn := openFileNameW{
		lStructSize:    152,
		hwndOwner:      owner,
		lpstrFilter:    mustUTF16("所有文件 (*.*)\x00*.*\x00\x00"),
		nFilterIndex:   1,
		lpstrFile:      &buf[0],
		nMaxFile:       uint32(len(buf)),
		lpstrTitle:     mustUTF16("选择要删除的文件（可按住 Ctrl / Shift 多选）"),
		flags:          0x00000200 | 0x00080000 | 0x00001000 | 0x00000800 | 0x00000004 | 0x00000008 | 0x00000002,
	}
	r, _, _ := pGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	if r == 0 {
		return nil
	}
	// 单文件：缓冲里只有一个完整路径；多文件："目录\0文件1\0文件2\0…\0\0"
	parts := splitMultiSZ(buf)
	if len(parts) == 0 {
		return nil
	}
	if len(parts) == 1 {
		return parts
	}
	dir := strings.TrimRight(parts[0], `\`)
	var out []string
	for _, p := range parts[1:] {
		if strings.ContainsAny(p, `\/:`) {
			out = append(out, p)
		} else {
			out = append(out, dir+`\`+p)
		}
	}
	return out
}

func splitMultiSZ(buf []uint16) []string {
	var out []string
	start := 0
	for i, c := range buf {
		if c == 0 {
			if i == start {
				break
			}
			out = append(out, windows.UTF16ToString(buf[start:i]))
			start = i + 1
		}
	}
	return out
}

// pickFolder 弹出选择文件夹对话框。
func pickFolder(owner uintptr, title string) string {
	disp := make([]uint16, 260)
	path := make([]uint16, 32768)
	bi := browseInfoW{
		hwndOwner:      owner,
		pszDisplayName: &disp[0],
		lpszTitle:      mustUTF16(title),
		ulFlags:        0x0001 | 0x0010 | 0x0040, // RETURNONLYFSDIRS | EDITBOX | NEWDIALOGSTYLE
	}
	pidl, _, _ := pSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return ""
	}
	defer pCoTaskMemFree.Call(pidl)
	r, _, _ := pSHGetPathFromIDListW.Call(pidl, uintptr(unsafe.Pointer(&path[0])))
	if r == 0 {
		return ""
	}
	return windows.UTF16ToString(path)
}