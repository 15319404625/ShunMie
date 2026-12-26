package main

// 系统关键路径硬保护：无论强力模式还是命令行参数，都无法删除这些位置。
// 只阻止“把系统本身删没”的灾难性操作；系统盘里用户自己的文件、软件残留、临时目录等照常可删。

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/sys/windows"
)

var (
	protOnce      sync.Once
	protExact     []string        // 等于或为其祖先时禁止
	protSubtree   []string        // 等于或位于其内部时禁止
	protRootNames map[string]bool // 任意本地盘根目录下的保留项
)

func envStr(n string) string {
	return os.Getenv(n)
}

func lowerClean(p string) string {
	p = strings.ToLower(p)
	p = strings.TrimRight(p, `\`)
	return p
}

func initProtected() {
	protOnce.Do(func() {
		sd := lowerClean(envStr("SystemDrive"))
		if sd == "" {
			sd = "c:"
		}
		root := lowerClean(envStr("SystemRoot"))
		if root == "" {
			root = sd + `\windows`
		}
		exact := []string{
			root,
			sd + `\users`,
			sd + `\documents and settings`,
		}
		for _, v := range []string{"ProgramFiles", "ProgramFiles(x86)", "ProgramData", "USERPROFILE", "PUBLIC", "ALLUSERSPROFILE"} {
			if s := lowerClean(envStr(v)); s != "" && len(s) > 3 {
				exact = append(exact, s)
			}
		}
		protExact = dedup(exact)
		sm := []string{
			root + `\system32`, root + `\syswow64`, root + `\winsxs`, root + `\servicing`,
			root + `\assembly`, root + `\fonts`, root + `\inf`, root + `\security`,
			root + `\systemapps`, root + `\systemresources`, root + `\uus`, root + `\boot`,
			root + `\recovery`, root + `\appcompat`, root + `\apppatch`, root + `\registration`,
			root + `\csc`, root + `\microsoft.net`, root + `\diagnostics`, root + `\tracing`,
			root + `\speech`, root + `\speech_onecore`, root + `\immersivecontrolpanel`,
			root + `\schemas`, root + `\provisioning`, root + `\elam`, root + `\bcastdvr`,
		}
		protSubtree = dedup(sm)
		protRootNames = map[string]bool{
			"pagefile.sys": true, "swapfile.sys": true, "hiberfil.sys": true,
			"bootmgr": true, "bootnxt": true, "bootmgr.efi": true, "ntldr": true,
			"dumpstack.log": true, "dumpstack.log.tmp": true, "bootstat.dat": true,
			"system volume information": true, "$recycle.bin": true, "recovery": true,
			"config.msi": true, "msocache": true, "perflogs": true,
			"$windows.~bt": true, "$windows.~ws": true, "boot": true, "efi": true,
			"documents and settings": true, "windows": false,
		}
	})
}

func dedup(in []string) []string {
	seen := map[string]bool{}
	out := in[:0]
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func isAncestorOf(a, b string) bool {
	return len(a) < len(b) && strings.HasPrefix(b, a) && b[len(a)] == '\\'
}

// normalizeTarget 规范化用户给出的路径：去引号/空白、展开为绝对路径、去掉尾部反斜杠。
func normalizeTarget(p string) string {
	p = strings.TrimSpace(p)
	p = strings.Trim(p, `"`)
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, `\\?\UNC\`) {
		p = `\\` + p[8:]
	} else if strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `\\.\`) {
		p = p[4:]
	}
	u, err := windows.UTF16PtrFromString(p)
	if err == nil {
		buf := make([]uint16, 32768)
		n, err2 := windows.GetFullPathName(u, uint32(len(buf)), &buf[0], nil)
		if err2 == nil && n > 0 && int(n) < len(buf) {
			p = windows.UTF16ToString(buf[:n])
		}
	}
	for len(p) > 3 && strings.HasSuffix(p, `\`) {
		p = p[:len(p)-1]
	}
	return p
}

// protectedReason 1.3.0 起硬保护已全部取消：不再拦截任何文件/文件夹路径（删除力度优先）。
// 仅保留函数签名，调用方无需改动。
func protectedReason(p string) string { return "" }

// 保证 filepath 包被使用（某些构建标签下用于路径比较）
var _ = filepath.Clean