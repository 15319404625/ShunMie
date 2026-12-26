package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

const (
	appName      = "瞬灭"
	appVersion   = "1.4.0"
	appExeName   = "ShunMie.exe"
	appKey       = "ShunMie"
	appDisplay   = "瞬灭删除"
	appPublisher = "ShunMie"
	appTagline   = "极速 · 强力 · 彻底"
)

type cliArgs struct {
	mode       string
	targets    []string
	silent     bool
	dir        string
	threads    int
	shred      bool
	shredSet   bool
	superShred bool
	superSet   bool
	power      bool
	powerSet   bool
	vanish     bool
	vanishSet  bool
	noKill     bool
	keepMenus  bool
	noMenus    bool
	noShortcut bool
	cancelAfter int
}

var cli cliArgs

func main() {
	enablePrivileges() // SeBackup / SeRestore / SeTakeOwnership / SeDebug 等（后面 FILE_OPEN_FOR_BACKUP_INTENT 依赖它）
	args := os.Args[1:]
	cli.power = true
	cli.vanish = true
	cli.shred = true
	cli.superShred = true // 1.3.0：命令行与界面默认都是史诗粉碎（--no-shred / --no-super-shred 可关）
	for i := 0; i < len(args); i++ {
		a := args[i]
		al := strings.ToLower(a)
		switch {
		case al == "--help" || al == "-h" || al == "/?" || al == "-help" || al == "/help":
			f := openConsole()
			if f != nil {
				fmt.Fprint(f, usageText())
			}
			return
		case al == "--version" || al == "-v":
			if f := openConsole(); f != nil {
				fmt.Fprintf(f, "%s %s\n", appName, appVersion)
			}
			return
		case al == "--nogui" || al == "--console" || al == "-c":
			cli.mode = "nogui"
		case al == "--delete":
			if cli.mode == "" {
				cli.mode = "gui"
			}
		case al == "--install":
			cli.mode = "install"
		case al == "--uninstall":
			cli.mode = "uninstall"
		case al == "--silent" || al == "-s":
			cli.silent = true
		case al == "--shred":
			cli.shred, cli.shredSet = true, true
		case al == "--no-shred":
			cli.shred, cli.shredSet = false, true
		case al == "--super-shred" || al == "--super":
			cli.superShred, cli.superSet = true, true
			cli.shred, cli.shredSet = true, true
		case al == "--no-super-shred" || al == "--no-super":
			cli.superShred, cli.superSet = false, true
		case al == "--super-shred" || al == "--super":
			cli.superShred, cli.superSet = true, true
			cli.shred, cli.shredSet = true, true
		case al == "--no-super-shred" || al == "--no-super":
			cli.superShred, cli.superSet = false, true
		case al == "--power":
			cli.power, cli.powerSet = true, true
		case al == "--no-power":
			cli.power, cli.powerSet = false, true
		case al == "--vanish":
			cli.vanish, cli.vanishSet = true, true
		case al == "--no-vanish":
			cli.vanish, cli.vanishSet = false, true
		case al == "--no-kill":
			cli.noKill = true
		case al == "--no-shortcut":
			cli.noShortcut = true
		case al == "--no-menu":
			cli.noMenus = true
		case strings.HasPrefix(al, "--dir="):
			cli.dir = a[len("--dir="):]
		case strings.HasPrefix(al, "--threads="):
			cli.threads, _ = strconv.Atoi(a[len("--threads="):])
		case strings.HasPrefix(al, "--cancel-after="):
			cli.cancelAfter, _ = strconv.Atoi(a[len("--cancel-after="):])
		case strings.HasPrefix(a, "-"):
			// 忽略未知开关
		default:
			cli.targets = append(cli.targets, a)
		}
	}
	if cli.threads == 0 {
		if v := envStr("SHUNMIE_THREADS"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				cli.threads = n
			}
		}
	}
	if cli.noKill {
		noKillLockers = true
	}

	switch cli.mode {
	case "nogui":
		os.Exit(runConsole(cli.targets, cliOptions()))
	case "install":
		os.Exit(runInstallCLI(cli.dir, cli.silent))
	case "uninstall":
		os.Exit(runUninstallCLI(cli.silent))
	case "gui":
		guiRun(cli.targets)
	default:
		if len(cli.targets) > 0 {
			guiRun(cli.targets)
		} else {
			guiRun(nil)
		}
	}
}

func cliOptions() DelOptions {
	o := DelOptions{
		Power:      cli.power,
		Shred:      cli.shred,
		SuperShred: cli.superShred,
		Vanish:     cli.vanish,
		Threads:    cli.threads,
	}
	if o.SuperShred {
		o.Shred = true
	}
	return o
}

func shredLabel(o DelOptions) string {
	if o.SuperShred {
		return "史诗（0x00→0xFF→随机→0x00→随机 五遍 + 写穿透 + 随机改名 + ADS）"
	}
	if o.Shred {
		return "快速（随机单遍）"
	}
	return "关"
}

func usageText() string {
	return appName + " " + appVersion + " — " + appTagline + "的 Windows 文件/文件夹删除器\n" +
		"\n用法:\n" +
		"  " + appExeName + "                         打开主界面（拖入文件/文件夹即可删除）\n" +
		"  " + appExeName + " <文件或文件夹>...        直接开始删除（拖到程序图标上也可以）\n" +
		"  " + appExeName + " --delete <路径>...        同上（右键菜单使用）\n" +
		"  " + appExeName + " --nogui [选项] <路径>...  纯命令行模式，输出进度与汇总\n" +
		"  " + appExeName + " --install [--silent] [--dir=安装目录]\n" +
		"  " + appExeName + " --uninstall [--silent]\n" +
		"\n选项:\n" +
		"  --shred        快速粉碎：删除前用随机数据覆写整个文件一遍（速度优先）\n" +
		"  --super-shred  史诗粉碎（默认）：0x00→0xFF→随机→0x00→随机 五遍覆写 + 写穿透直写落盘 + 删除前随机改名 + 清除备用数据流；≥8MB 自动 8 路分片并行\n" +
		"  --no-shred     关闭粉碎\n" +
		"  --no-power     关闭强力模式（不夺权、不结束占用进程、不安排重启删除）\n" +
		"  --no-vanish    不预先改名隐藏目标\n" +
		"  --no-kill      强力模式下也不结束占用进程\n" +
		"  --threads=N    指定并行工作协程数（默认 64，范围 8~64）\n"
}

var procAttachConsole = kernel32.NewProc("AttachConsole")

// openConsole 让 GUI 子系统的 exe 在命令行里也能输出文字。
func openConsole() *os.File {
	h, err := windows.GetStdHandle(windows.STD_OUTPUT_HANDLE)
	if err == nil && h != 0 && h != windows.InvalidHandle {
		return os.Stdout
	}
	if procAttachConsole.Find() == nil {
		if r, _, _ := procAttachConsole.Call(uintptr(^uint32(0)) /* ATTACH_PARENT_PROCESS */); r != 0 {
			if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
				return f
			}
		}
	}
	if false {
		if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
			return f
		}
	}
	return nil
}

func runConsole(targets []string, opts DelOptions) int {
	out := openConsole()
	if out == nil {
		// 没有控制台也允许跑（结果无处输出）
		out, _ = os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	}
	if len(targets) == 0 {
		fmt.Fprint(out, usageText())
		return 1
	}
	var accepted []string
	rejected := 0
	for _, t := range targets {
		p := normalizeTarget(t)
		if p == "" {
			continue
		}
		if reason := protectedReason(p); reason != "" {
			fmt.Fprintf(out, "[拒绝] %s\n       原因: %s\n", p, reason)
			rejected++
			continue
		}
		accepted = append(accepted, p)
	}
	fmt.Fprintf(out, "%s %s | 线程 %s | 强力模式 %s | 粉碎 %s | 立即隐藏 %s\n",
		appName, appVersion, threadsLabel(opts.Threads), onOff(opts.Power), shredLabel(opts), onOff(opts.Vanish))
	if len(accepted) == 0 {
		fmt.Fprintf(out, "没有可删除的目标。\n")
		return 2
	}
	eng := NewEngine()
	eng.Start(accepted, opts)
	if cli.cancelAfter > 0 {
		time.AfterFunc(time.Duration(cli.cancelAfter)*time.Millisecond, eng.Cancel)
	}
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-eng.DoneCh():
			goto done
		case <-ticker.C:
			sv := eng.Snapshot()
			fmt.Fprintf(out, "\r[删除中] 文件 %s | 目录 %s | 释放 %s | 失败 %s | 用时 %s   ",
				fmtCount(sv.Files), fmtCount(sv.Dirs), fmtBytes(sv.Bytes), fmtCount(sv.Failed), fmtClock(sv.Elapsed))
		}
	}
done:
	sv := eng.Snapshot()
	fmt.Fprintf(out, "\r%s\r", strings.Repeat(" ", 110))
	status := "完成"
	if sv.Canceled {
		status = "已中止"
	} else if sv.Failed > 0 {
		status = "部分完成"
	}
	items := sv.Files + sv.Dirs
	rate := float64(items) / sv.Elapsed.Seconds()
	fmt.Fprintf(out, "[%s] 已删除 文件 %s / 目录 %s（共 %s 项），释放 %s，用时 %s，平均 %s 项/秒\n",
		status, fmtCount(sv.Files), fmtCount(sv.Dirs), fmtCount(items), fmtBytes(sv.Bytes), fmtDur(sv.Elapsed), fmtCount(int64(rate)))
	if sv.Shredded > 0 {
		fmt.Fprintf(out, "粉碎覆写 %s 个文件（共 %s，%s）\n", fmtCount(sv.Shredded), fmtBytes(sv.ShredBytes), shredShort(sv.Super))
	}
	if sv.Killed > 0 {
		fmt.Fprintf(out, "结束占用进程 %s 个\n", fmtCount(sv.Killed))
	}
	if sv.Reboot > 0 {
		fmt.Fprintf(out, "安排重启后删除 %s 项\n", fmtCount(sv.Reboot))
	}
	if sv.Failed > 0 {
		fmt.Fprintf(out, "失败 %s 项（列出前 %d 项）:\n", fmtCount(sv.Failed), len(sv.Fails))
		for i, f := range sv.Fails {
			if i >= 20 {
				break
			}
			fmt.Fprintf(out, "  - %s\n      %s\n", f.Path, f.Reason)
		}
	}
	if sv.Canceled {
		return 3
	}
	if sv.Failed > 0 || rejected > 0 {
		return 2
	}
	return 0
}

func shredShort(super bool) string {
	if super {
		return "史诗粉碎"
	}
	return "快速粉碎"
}

func onOff(b bool) string {
	if b {
		return "开"
	}
	return "关"
}

func threadsLabel(n int) string {
	if n <= 0 {
		return "自动（" + strconv.Itoa(defaultWorkers) + " 路）"
	}
	if n > maxWorkers {
		n = maxWorkers
	}
	return strconv.Itoa(n) + " 路"
}