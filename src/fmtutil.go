package main

import (
	"fmt"
	"strings"
	"time"
)

// fmtCount 把数字格式化成带千位分隔符的字符串。
func fmtCount(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := fmt.Sprintf("%d", n)
	if len(s) <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}
	var b strings.Builder
	pre := len(s) % 3
	if pre > 0 {
		b.WriteString(s[:pre])
	}
	for i := pre; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// fmtBytes 人类可读的容量。
func fmtBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	const k = 1024
	if n < k {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KB", "MB", "GB", "TB", "PB"}
	v := float64(n)
	i := -1
	for v >= k && i < len(units)-1 {
		v /= k
		i++
	}
	if v >= 100 {
		return fmt.Sprintf("%.0f %s", v, units[i])
	}
	return fmt.Sprintf("%.2f %s", v, units[i])
}

// fmtSpeedBytes 速度（字节/秒）。
func fmtSpeedBytes(bps float64) string {
	if bps < 0 {
		bps = 0
	}
	return fmtBytes(int64(bps)) + "/s"
}

// fmtDur 耗时展示。
func fmtDur(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	s := d.Seconds()
	if s < 60 {
		return fmt.Sprintf("%.2f 秒", s)
	}
	m := int(s) / 60
	sec := s - float64(m*60)
	return fmt.Sprintf("%d 分 %.1f 秒", m, sec)
}

// fmtClock 进度用时（mm:ss.d）
func fmtClock(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	t := int(d.Milliseconds())
	ds := t / 100
	cs := ds % 10
	sec := (ds / 10) % 60
	min := ds / 600
	if min >= 60 {
		hr := min / 60
		min = min % 60
		return fmt.Sprintf("%d:%02d:%02d.%d", hr, min, sec, cs)
	}
	return fmt.Sprintf("%02d:%02d.%d", min, sec, cs)
}

// shortPath 过长路径的中间省略（保留盘符与尾部文件名）。
func shortPath(p string, max int) string {
	r := []rune(p)
	if len(r) <= max {
		return p
	}
	keep := max - 1
	head := keep / 3
	tail := keep - head
	return string(r[:head]) + "…" + string(r[len(r)-tail:])
}