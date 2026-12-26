package main

// ShunMie 删除引擎（HyperCore）：
//   - 单遍流式：枚举到就删，不做预扫描，不构建整棵树
//   - 目录句柄 + 相对打开：用父目录句柄和短名打开子项，不拼接完整路径、不受 MAX_PATH 限制
//   - NtSetInformationFile(FileDispositionInformationEx)：一次打开即标记删除（POSIX 语义 + 忽略只读 + 强制镜像节区）
//   - 任务窃取：扁平大目录拆成文件批任务，多个工作协程并行删；子目录回收采用引用计数
//   - 慢路径兜底：清属性 → 夺取所有权 + 清空 DACL → 结束占用进程 → 旧式 Win32 → 重启后删除

import (
	crand "crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var traceCount atomic.Int64
var traceOn = os.Getenv("SHUNMIE_TRACE") != ""

func trace(format string, a ...interface{}) {
	if traceOn && traceCount.Add(1) <= 12 {
		fmt.Fprintf(os.Stderr, "[trace] "+format+"\n", a...)
	}
}

type DelOptions struct {
	Power      bool // 强力模式：清属性、夺取所有权、结束占用进程、重启后删除
	Shred      bool // 快速粉碎：删除前用随机数据覆写整个文件一遍（不等落盘）
	SuperShred bool // 超级粉碎：0x00 → 0xFF → 随机 三遍覆写 + 每遍强制落盘 + 删除前随机改名 + 大文件分片并行
	Vanish     bool // 先改名隐藏：开始瞬间从原位置消失（失败/取消时自动还原）
	Threads    int
}

type Failure struct {
	Path   string
	Reason string
	Code   uint32
}

type StatView struct {
	Files, Dirs, Bytes, Failed, Reboot, Killed, Shredded int64
	ShredBytes                                           int64
	Super                                                bool
	Targets, TargetsLeft                                 int
	Elapsed                                              time.Duration
	Active                                               int64
	PendingOps, DoneOps                                  int64
	Done, Canceled                                       bool
	Fails                                                []Failure
	Threads                                              int
}

type fileEnt struct {
	name16  []uint16
	size    int64
	attr    uint32
	regular bool // 普通文件（非重解析点）
	isDir   bool // 目录符号链接/联接点为 true
}

type dirJob struct {
	parent   *dirJob
	name16   []uint16 // 相对父目录的名字
	fullPath string   // 仅根目标预先填写；子目录惰性拼接
	h        uintptr
	pending  atomic.Int32
	blocked  atomic.Bool
	gone     atomic.Bool // 已通过旧式 Win32 递归兜底整体删除
	isRoot   bool
	failCode uint32
	failMsg  string
}

func (d *dirJob) full() string {
	if d.fullPath == "" && d.parent != nil {
		d.fullPath = joinWin(d.parent.full(), windows.UTF16ToString(d.name16))
	}
	return d.fullPath
}

type workKind uint8

const (
	kindDir workKind = iota
	kindFiles
	kindAbs
)

type workItem struct {
	kind  workKind
	d     *dirJob
	files []fileEnt
	abs   string
}

// ---------- 无界任务队列（避免工作协程互相阻塞导致死锁） ----------

type workQueue struct {
	mu     sync.Mutex
	cond   *sync.Cond
	items  []workItem
	head   int
	closed bool
}

func newWorkQueue() *workQueue {
	q := &workQueue{}
	q.cond = sync.NewCond(&q.mu)
	return q
}

func (q *workQueue) push(it workItem) {
	q.mu.Lock()
	if !q.closed {
		q.items = append(q.items, it)
		q.cond.Signal()
	}
	q.mu.Unlock()
}

func (q *workQueue) pop() (workItem, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for q.head >= len(q.items) && !q.closed {
		q.cond.Wait()
	}
	if q.head >= len(q.items) {
		return workItem{}, false
	}
	it := q.items[q.head]
	q.items[q.head] = workItem{}
	q.head++
	if q.head == len(q.items) {
		q.items = q.items[:0]
		q.head = 0
	} else if q.head >= 2048 && q.head*2 >= len(q.items) {
		n := copy(q.items, q.items[q.head:])
		q.items = q.items[:n]
		q.head = 0
	}
	return it, true
}

func (q *workQueue) close() {
	q.mu.Lock()
	q.closed = true
	q.cond.Broadcast()
	q.mu.Unlock()
}

// ---------- 引擎 ----------

type vanishRec struct {
	orig   string
	now    string
	reboot bool // 其中有子项被安排到重启后删除：这个名字不能再改回去
}

type Engine struct {
	opts  DelOptions
	start time.Time
	endT  atomic.Int64 // unix nano

	files, dirs, bytes, failed, reboot, killed, shredded atomic.Int64
	shredBytes                                          atomic.Int64
	pendingOps, doneOps, activeWorkers                  atomic.Int64
	canceled, done                                      atomic.Bool
	rootsLeft                                           atomic.Int32

	q            *workQueue
	cancelCh     chan struct{}
	doneCh       chan struct{}
	workersWG    sync.WaitGroup
	rootsWG      sync.WaitGroup
	finishOnce   sync.Once
	cancelOnce   sync.Once
	threads      int
	targets      int

	mu        sync.Mutex
	live      map[uintptr]struct{}
	fails     []Failure
	failExtra int64
	vanished  []vanishRec

	bufPool   sync.Pool // 目录枚举缓冲 256KB
	shredPool sync.Pool // 粉碎上下文：4MB 覆写缓冲 + 随机数状态（每个使用者独立，用完归还）
}

func NewEngine() *Engine {
	e := &Engine{}
	e.bufPool.New = func() interface{} {
		b := make([]byte, 256*1024+4096)
		return &b
	}
	e.shredPool.New = func() interface{} {
		c := &shredCtx{}
		c.reseed()
		return c
	}
	return e
}

const (
	shredChunkBuf      = 16 << 20 // 每个粉碎协程的最大覆写块（按需从 64KB 逐步长到 16MB）
	bigShredThreshold  = 8 << 20  // 超过此大小的大文件启用分片并行覆写（写穿透直写）
	bigShredPiece      = 64 << 20 // 大文件分片粒度
	maxShredSubworkers = 16       // 单个大文件最多占用的并行覆写协程
	defaultWorkers     = 64       // 默认并行工作协程数（64 路）
	minWorkers         = 8
	maxWorkers         = 64
)

type shredPattern int

const (
	patZero shredPattern = iota
	patFF
	patRand
)

// shredCtx 是一个粉碎协程私有的覆写缓冲 + 随机数状态。
// 随机遍使用 xoshiro256**（256 位状态，每 8 字节 1 次输出，接近内存带宽速度），
// 每次取用前用 crypto/rand 重新播种 32 字节，保证不同文件 / 不同遍之间不可预测。
type shredCtx struct {
	buf []byte
	s   [4]uint64
}

func rotl64(x uint64, k uint) uint64 { return (x << k) | (x >> (64 - k)) }

func (c *shredCtx) reseed() {
	var b [32]byte
	if _, err := crand.Read(b[:]); err == nil {
		for i := 0; i < 4; i++ {
			c.s[i] = binary.LittleEndian.Uint64(b[i*8:])
		}
	} else {
		x := uint64(time.Now().UnixNano()) | 1
		for i := 0; i < 4; i++ {
			x ^= x << 13
			x ^= x >> 7
			x ^= x << 17
			c.s[i] = x
		}
	}
	if c.s[0]|c.s[1]|c.s[2]|c.s[3] == 0 {
		c.s[0] = 0x9E3779B97F4A7C15
	}
}

// next 返回下一个 64 位随机数（xoshiro256**）。
func (c *shredCtx) next() uint64 {
	s := &c.s
	res := rotl64(s[1]*5, 7) * 9
	t := s[1] << 17
	s[2] ^= s[0]
	s[3] ^= s[1]
	s[1] ^= s[2]
	s[0] ^= s[3]
	s[2] ^= t
	s[3] = rotl64(s[3], 45)
	return res
}

// ensure 按需分配覆写缓冲：小文件只用 64KB，大块逐步长到 shredChunkBuf。
func (c *shredCtx) ensure(n int) []byte {
	if len(c.buf) < n {
		sz := 64 << 10
		for sz < n {
			sz <<= 1
		}
		if sz > shredChunkBuf {
			sz = shredChunkBuf
		}
		c.buf = make([]byte, sz)
	}
	if n > len(c.buf) {
		n = len(c.buf)
	}
	return c.buf[:n]
}

func (c *shredCtx) fill(pat shredPattern, out []byte) {
	switch pat {
	case patZero:
		for i := range out {
			out[i] = 0
		}
	case patFF:
		for i := range out {
			out[i] = 0xFF
		}
	default:
		i := 0
		for ; i+8 <= len(out); i += 8 {
			binary.LittleEndian.PutUint64(out[i:], c.next())
		}
		if i < len(out) {
			v := c.next()
			for ; i < len(out); i++ {
				out[i] = byte(v)
				v >>= 8
			}
		}
	}
}

func (e *Engine) shredPlan() []shredPattern {
	if e.opts.SuperShred {
		return []shredPattern{patZero, patFF, patRand, patZero, patRand} // 史诗五遍：0x00→0xFF→随机→0x00→随机
	}
	if e.opts.Shred {
		return []shredPattern{patRand}
	}
	return nil
}

func (e *Engine) shredOn() bool { return e.opts.Shred || e.opts.SuperShred }

func joinWin(a, b string) string {
	if a == "" {
		return b
	}
	if strings.HasSuffix(a, `\`) {
		return a + b
	}
	return a + `\` + b
}

func isDotName(p *uint16, n int) bool {
	if n <= 0 || n > 2 {
		return false
	}
	if *p != '.' {
		return false
	}
	return n == 1 || *(*uint16)(unsafe.Add(unsafe.Pointer(p), 2)) == '.'
}

// Start 开始删除。paths 必须已规范化（绝对路径）。
func (e *Engine) Start(paths []string, opts DelOptions) {
	e.opts = opts
	e.start = time.Now()
	e.q = newWorkQueue()
	e.cancelCh = make(chan struct{})
	e.doneCh = make(chan struct{})
	e.live = make(map[uintptr]struct{}, 256)
	// 1.4.0：默认 64 路并行（64 个并发工作协程），可用 --threads=N / SHUNMIE_THREADS 在 8~64 间调整
	n := opts.Threads
	if n <= 0 {
		n = defaultWorkers
	}
	if n < minWorkers {
		n = minWorkers
	}
	if n > maxWorkers {
		n = maxWorkers
	}
	e.threads = n
	e.targets = len(paths)
	e.rootsWG.Add(len(paths))
	e.rootsLeft.Store(int32(len(paths)))
	for _, p := range paths {
		e.prepareRoot(p)
	}
	for i := 0; i < n; i++ {
		e.workersWG.Add(1)
		go e.worker()
	}
	go func() {
		e.rootsWG.Wait()
		e.finish()
	}()
}

func (e *Engine) DoneCh() <-chan struct{} { return e.doneCh }

func (e *Engine) push(it workItem) {
	e.pendingOps.Add(1)
	e.q.push(it)
}

// prepareRoot 把顶层目标放入队列；Vanish 模式下先把目标改名，让它在资源管理器里瞬间消失。
func (e *Engine) prepareRoot(p string) {
	attr, err := windows.GetFileAttributes(windows.StringToUTF16Ptr(extPathOf(p)))
	isDir := err == nil && attr&windows.FILE_ATTRIBUTE_DIRECTORY != 0 && attr&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
	actual := p
	// 仅对顶层文件夹做“改名隐藏”：文件删除本来就是瞬间完成，没必要改名
	if isDir && e.opts.Vanish {
		if np, ok := tryVanishRename(p); ok {
			actual = np
			e.mu.Lock()
			e.vanished = append(e.vanished, vanishRec{orig: p, now: np})
			e.mu.Unlock()
		}
	}
	if err != nil {
		// 不存在或不可访问：仍走一遍删除，让失败原因如实上报
		e.push(workItem{kind: kindAbs, abs: actual})
		return
	}
	if isDir {
		d := &dirJob{fullPath: actual, isRoot: true}
		e.push(workItem{kind: kindDir, d: d})
	} else {
		e.push(workItem{kind: kindAbs, abs: actual})
	}
}

func tryVanishRename(p string) (string, bool) {
	dir := dirOf(p)
	base := baseOf(p)
	if dir == "" || base == "" || strings.HasPrefix(base, ".~sm_") {
		return "", false
	}
	seed := uint32(time.Now().UnixNano()) ^ (windows.GetCurrentProcessId() << 16)
	for i := 0; i < 4; i++ {
		seed = seed*1664525 + 1013904223
		name := dir + `\.~sm_` + leftPadHex(seed, 8)
		src, err1 := windows.UTF16PtrFromString(extPathOf(p))
		dst, err2 := windows.UTF16PtrFromString(extPathOf(name))
		if err1 != nil || err2 != nil {
			return "", false
		}
		if windows.MoveFileEx(src, dst, 0) == nil {
			return name, true
		}
	}
	return "", false
}

func leftPadHex(v uint32, n int) string {
	const hexd = "0123456789abcdef"
	b := make([]byte, n)
	for i := n - 1; i >= 0; i-- {
		b[i] = hexd[v&0xf]
		v >>= 4
	}
	return string(b)
}

func dirOf(p string) string {
	i := strings.LastIndexByte(p, '\\')
	if i < 0 {
		return ""
	}
	if i == 2 && len(p) > 3 && p[1] == ':' {
		return p[:3]
	}
	return p[:i]
}

func baseOf(p string) string {
	i := strings.LastIndexByte(p, '\\')
	if i < 0 {
		return p
	}
	return p[i+1:]
}

func (e *Engine) worker() {
	defer e.workersWG.Done()
	for {
		if e.canceled.Load() {
			return
		}
		it, ok := e.q.pop()
		if !ok {
			return
		}
		e.pendingOps.Add(-1)
		if e.canceled.Load() {
			return
		}
		e.activeWorkers.Add(1)
		e.exec(it)
		e.activeWorkers.Add(-1)
		e.doneOps.Add(1)
	}
}

func (e *Engine) exec(it workItem) {
	switch it.kind {
	case kindDir:
		e.processDir(it.d)
	case kindFiles:
		e.deleteBatch(it.d, it.files)
	case kindAbs:
		e.deleteRootAbs(it.abs)
	}
}

// ---------- 目录处理 ----------

func (e *Engine) processDir(d *dirJob) {
	if e.canceled.Load() {
		d.pending.Store(1)
		e.finalizeDir(d)
		return
	}
	access := uint32(ntDelete | ntListDir | ntReadAttrs | ntSync | ntTraverse)
	options := uint32(optDirOnly | optSyncNoAlert | optOpenReparse | optBackupIntent)
	open := func() (uintptr, uint32) {
		if d.isRoot {
			return ntOpenAbs(ntPathOf(d.fullPath), access, ntShareAll, options)
		}
		return ntOpenRelative16(d.parent.h, d.name16, access, ntShareAll, options)
	}
	h, st := open()
	if st != statusSuccess && e.opts.Power && st != statusNoSuchFile && st != statusObjectNameNotFound {
		clearAttributes(d.full())
		h, st = open()
		if st != statusSuccess && (st == statusAccessDenied || st == statusCannotDelete || st == statusSharingViolation) {
			if setOwnerAndDacl(d.full()) {
				h, st = open()
			}
		}
	}
	if st != statusSuccess {
		// NT 打不开这个目录（奇怪的状态码 / 特殊重解析点 / 权限绕不开）：用旧式 Win32 API 递归兜底，
		// 保证文件夹连同里面的子文件夹、文件一起删干净，而不是只删掉能删的那部分。
		if e.opts.Power && !e.canceled.Load() {
			full := d.full()
			if e.legacyNukeSubtree(full) {
				e.legacyRemoveDir(full)
				e.dirs.Add(1)
				d.gone.Store(true)
				d.pending.Store(1)
				e.finalizeDir(d)
				return
			}
		}
		d.blocked.Store(true)
		d.failCode = st
		d.pending.Store(1)
		e.finalizeDir(d)
		return
	}
	d.h = h
	e.register(h)
	d.pending.Store(1) // 自身守卫：枚举与入队完成前不会被提前收尾

	bufp := e.bufPool.Get().(*[]byte)
	buf := *bufp
	first := true
	var subdirs [][]uint16
	var files []fileEnt
	parallel := false
	var enumErr uint32
	const inlineLimit = 160
	const batchSize = 64

for {
		if e.canceled.Load() {
			break
		}
		st, n := ntQueryDir(h, buf, first)
		first = false
		if st == statusNoMoreFiles || st == statusNoSuchFile {
			break
		}
		if st != statusSuccess && st != statusBufferOverflow && st != statusMoreEntries {
			enumErr = st
			break
		}
		if n <= 0 {
			break
		}
		off := 0
		for off+68 <= n {
			ent := (*fileFullDirInfo)(unsafe.Pointer(&buf[off]))
			nlen := int(ent.FileNameLength) / 2
			if off+68+nlen*2 > n || nlen == 0 {
				break
			}
			namePtr := (*uint16)(unsafe.Add(unsafe.Pointer(ent), 68))
			if !isDotName(namePtr, nlen) {
				attr := ent.FileAttributes
				isReparse := attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
				if attr&windows.FILE_ATTRIBUTE_DIRECTORY != 0 && !isReparse {
					nm := make([]uint16, nlen)
					copy(nm, unsafe.Slice(namePtr, nlen))
					subdirs = append(subdirs, nm)
				} else {
					fe := fileEnt{attr: attr, regular: !isReparse, isDir: attr&windows.FILE_ATTRIBUTE_DIRECTORY != 0}
					if !isReparse {
						fe.size = ent.EndOfFile
						if fe.size < 0 {
							fe.size = 0
						}
					}
					fe.name16 = make([]uint16, nlen)
					copy(fe.name16, unsafe.Slice(namePtr, nlen))
					files = append(files, fe)
					if !parallel && len(files) > inlineLimit {
						parallel = true
					}
					if parallel && len(files) >= batchSize {
						d.pending.Add(1)
						e.push(workItem{kind: kindFiles, d: d, files: files})
						files = nil
					}
				}
			}
			if ent.NextEntryOffset == 0 {
				break
			}
			no := int(ent.NextEntryOffset)
			if no <= 0 || off+no >= n {
				break
			}
			off += no
		}
	}
	e.bufPool.Put(bufp)

	if e.canceled.Load() {
		if d.pending.Add(-1) == 0 {
			e.finalizeDir(d)
		}
		return
	}
	if enumErr != 0 {
		d.blocked.Store(true)
		d.failCode = enumErr
		// 已入队的批次照常删，之后统一收尾
		if d.pending.Add(-1) == 0 {
			e.finalizeDir(d)
		}
		return
	}

	if parallel {
		if len(files) > 0 {
			d.pending.Add(1)
			e.push(workItem{kind: kindFiles, d: d, files: files})
			files = nil
		}
	} else {
		for i := range files {
			if e.canceled.Load() {
				break
			}
			e.deleteRel(d, h, &files[i])
		}
		files = nil
	}
	for i := range subdirs {
		if e.canceled.Load() {
			break
		}
		child := &dirJob{parent: d, name16: subdirs[i]}
		subdirs[i] = nil
		d.pending.Add(1)
		e.push(workItem{kind: kindDir, d: child})
	}
	if d.pending.Add(-1) == 0 {
		e.finalizeDir(d)
	}
}

func (e *Engine) deleteBatch(d *dirJob, files []fileEnt) {
	h := d.h
	for i := range files {
		if e.canceled.Load() {
			break
		}
		e.deleteRel(d, h, &files[i])
	}
	if d.pending.Add(-1) == 0 {
		e.finalizeDir(d)
	}
}

// finalizeDir 在某个目录的待办计数归零时收尾，并沿父链向上传递。
func (e *Engine) finalizeDir(d *dirJob) {
	for d != nil {
		ok := false
		if e.canceled.Load() {
			e.closeDirHandle(d)
		} else {
			ok = e.tryDeleteDir(d)
		}
		if !ok {
			d.blocked.Store(true)
			if d.parent != nil {
				d.parent.blocked.Store(true)
			}
		}
		if d.isRoot {
			e.rootsLeft.Add(-1)
			e.rootsWG.Done()
			return
		}
		p := d.parent
		if p.pending.Add(-1) != 0 {
			return
		}
		d = p
	}
}

func (e *Engine) closeDirHandle(d *dirJob) {
	if d.h != 0 {
		e.unregister(d.h)
		ntClose(d.h)
		d.h = 0
	}
}

func (e *Engine) tryDeleteDir(d *dirJob) bool {
	if d.gone.Load() {
		return true
	}
	if d.blocked.Load() {
		if d.h != 0 {
			e.closeDirHandle(d)
		}
		if d.failCode != 0 {
			e.recordFail(d.full(), d.failCode)
		} else if d.failMsg != "" {
			e.recordFailMsg(d.full(), d.failMsg)
		} else {
			e.recordFailMsg(d.full(), "目录内有未能删除的项目")
		}
		return false
	}
	h := d.h
	st := ntSetDisposition(h, true)
	if st == statusSuccess {
		e.unregister(h)
		ntClose(h)
		d.h = 0
		e.dirs.Add(1)
		return true
	}
	if h != 0 {
		e.closeDirHandle(d)
	}
	full := d.full()
	if e.opts.Power {
		clearAttributes(full)
		if e.legacyRemoveDir(full) {
			e.dirs.Add(1)
			return true
		}
		if st == statusAccessDenied || st == statusCannotDelete || st == statusDirNotEmpty || st == statusSharingViolation {
			if setOwnerAndDacl(full) {
				if e.legacyRemoveDir(full) {
					e.dirs.Add(1)
					return true
				}
			}
		}
		// 子项里有“重启后删除”的，目录同样安排到重启后清理
		if scheduleDeleteOnReboot(full) {
			e.reboot.Add(1)
			e.markRebootInsideVanish(full)
			return true
		}
	} else if e.legacyRemoveDir(full) {
		e.dirs.Add(1)
		return true
	}
	e.recordFail(full, st)
	return false
}

// legacyFileDone 旧式兜底删除文件后的计数（这类文件没有经过粉碎覆写）。
func (e *Engine) legacyFileDone(size int64, regular bool) {
	e.files.Add(1)
	if regular {
		e.bytes.Add(size)
	}
}

// legacyDeleteChild 用 Win32 API 删除单个子项（文件 / 目录符号链接 / 空目录）。
func (e *Engine) legacyDeleteChild(p string, isDir bool) bool {
	ptr, err := windows.UTF16PtrFromString(extPathOf(p))
	if err != nil {
		return false
	}
	windows.SetFileAttributes(ptr, windows.FILE_ATTRIBUTE_NORMAL)
	if windows.DeleteFile(ptr) == nil {
		return true
	}
	if windows.RemoveDirectory(ptr) == nil {
		return true
	}
	return false
}

// legacyNukeWalk 用 Win32 API 递归清空目录 dir 下的全部子项（不删 dir 本身）；全部成功返回 true。
func (e *Engine) legacyNukeWalk(dir string) bool {
	ok := true
	pat := extPathOf(joinWin(dir, "*"))
	pp, err := windows.UTF16PtrFromString(pat)
	if err != nil {
		return false
	}
	var wfd windows.Win32finddata
	h, err := windows.FindFirstFile(pp, &wfd)
	if err != nil {
		// 空目录或无法枚举
		return dirIsEmpty(dir)
	}
	defer windows.FindClose(h)
	for {
		if e.canceled.Load() {
			return false
		}
		name := windows.UTF16ToString(wfd.FileName[:])
		if name != "." && name != ".." {
			child := joinWin(dir, name)
			attr := wfd.FileAttributes
			if attr&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
				if attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
					if e.legacyDeleteChild(child, true) {
						e.dirs.Add(1)
					} else {
						ok = false
					}
				} else {
					sub := e.legacyNukeWalk(child)
					if sub && e.legacyRemoveDir(child) {
						e.dirs.Add(1)
					} else {
						ok = false
					}
				}
			} else {
				regular := attr&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
				size := int64(wfd.FileSizeHigh)<<32 | int64(uint32(wfd.FileSizeLow))
				if e.legacyDeleteChild(child, false) || e.legacyDeleteWin32(child) {
					e.legacyFileDone(size, regular)
				} else {
					ok = false
				}
			}
		}
		if err := windows.FindNextFile(h, &wfd); err != nil {
			break
		}
	}
	return ok
}

// legacyDeleteWin32 清除属性后再试一次 DeleteFileW / RemoveDirectoryW。
func (e *Engine) legacyDeleteWin32(p string) bool {
	return e.legacyDelete(p, &fileEnt{isDir: false})
}

// dirIsEmpty 判断目录是否为空（FindFirstFile 失败时用）。
func dirIsEmpty(dir string) bool {
	pp, err := windows.UTF16PtrFromString(extPathOf(joinWin(dir, "*")))
	if err != nil {
		return false
	}
	var wfd windows.Win32finddata
	h, err := windows.FindFirstFile(pp, &wfd)
	if err != nil {
		return true
	}
	defer windows.FindClose(h)
	for {
		name := windows.UTF16ToString(wfd.FileName[:])
		if name != "." && name != ".." {
			return false
		}
		if err := windows.FindNextFile(h, &wfd); err != nil {
			break
		}
	}
	return true
}

// legacyNukeSubtree 递归清空目录 root 的全部内容（不删 root 本身）；目录本身为空 / 全部清空返回 true。
func (e *Engine) legacyNukeSubtree(root string) bool {
	// 先清属性（只读/系统目录会挡住枚举后的删除）
	clearAttributes(root)
	return e.legacyNukeWalk(root)
}

func (e *Engine) legacyRemoveDir(p string) bool {
	ptr, err := windows.UTF16PtrFromString(extPathOf(p))
	if err != nil {
		return false
	}
	windows.SetFileAttributes(ptr, windows.FILE_ATTRIBUTE_NORMAL)
	return windows.RemoveDirectory(ptr) == nil
}

// legacyDelete 旧式 Win32 删除回退（先清属性）。
func (e *Engine) legacyDelete(p string, fe *fileEnt) bool {
	ptr, err := windows.UTF16PtrFromString(extPathOf(p))
	if err != nil {
		return false
	}
	windows.SetFileAttributes(ptr, windows.FILE_ATTRIBUTE_NORMAL)
	if fe.isDir {
		if windows.RemoveDirectory(ptr) == nil {
			return true
		}
		return windows.DeleteFile(ptr) == nil
	}
	if windows.DeleteFile(ptr) == nil {
		return true
	}
	return windows.RemoveDirectory(ptr) == nil
}

// ---------- 单个文件的删除与全部兜底 ----------

func (e *Engine) deleteRel(d *dirJob, h uintptr, fe *fileEnt) {
	plan := e.shredPlan()
	// 超级粉碎：删除前先把文件改成一个随机名（抹掉原文件名痕迹）
	if len(plan) > 0 && e.opts.SuperShred && fe.regular && fe.size > 0 {
		if nn, ok := renameForShred(d.full(), fe.name16); ok {
			fe.name16 = nn
		}
	}
	options := uint32(optOpenReparse | optBackupIntent | optSyncNoAlert)
	if !fe.isDir {
		options |= optFileOnly
	}
	access := uint32(ntDelete | ntSync | ntReadAttrs)
	shred := len(plan) > 0 && fe.regular && fe.size > 0
	if shred {
		access |= ntWriteData
	}
	super := len(plan) > 0 && e.opts.SuperShred
	shredded := false
	doShred := func(nh uintptr, direct bool) {
		if !shred || shredded {
			return
		}
		shredded = true
		full := joinWin(d.full(), windows.UTF16ToString(fe.name16))
		if super {
			e.wipeADS(nh, h, fe.name16, "", false)
		}
		if fe.size >= bigShredThreshold {
			if e.shredBig(full, fe.size, plan) {
				e.shredBytes.Add(fe.size)
				return
			}
			// 分片失败则退回单句柄顺序覆写
		}
		if e.shredHandle(nh, fe.size, plan, direct) {
			e.shredBytes.Add(fe.size)
		}
	}
	try := func() uint32 {
		opts := options
		if super {
			opts |= optWriteThrough | optSequential
		}
		nh, st := ntOpenRelative16(h, fe.name16, access, ntShareAll, opts)
		direct := super
		if st == statusInvalidParameter && super {
			// 个别文件系统不支持写穿透：退回普通缓冲句柄（每遍后用 FlushFileBuffers 落盘）
			nh, st = ntOpenRelative16(h, fe.name16, access, ntShareAll, options)
			direct = false
		}
		if st != statusSuccess {
			return st
		}
		doShred(nh, direct)
		st = ntSetDisposition(nh, false)
		ntClose(nh)
		return st
	}

	st := try()
	if st == statusSuccess {
		e.fileDone(fe)
		return
	}
	trace("deleteRel fast fail name=%s st=0x%08x", windows.UTF16ToString(fe.name16), st)
	if e.canceled.Load() {
		return
	}

	full := joinWin(d.full(), windows.UTF16ToString(fe.name16))
	first := st
	if e.opts.Power {
		clearAttributes(full)
		if st = try(); st == statusSuccess {
			e.fileDone(fe)
			return
		}
		if st == statusAccessDenied || st == statusCannotDelete || st == statusSharingViolation || st == statusPrivilegeNotHeld {
			if setOwnerAndDacl(full) {
				if st = try(); st == statusSuccess {
					e.fileDone(fe)
					return
				}
			}
		}
	}
	if st == statusSharingViolation || st == statusAccessDenied || st == statusCannotDelete || st == statusDeletePending {
		for i := 0; i < 3; i++ {
			if e.canceled.Load() {
				return
			}
			if e.opts.Power && (st == statusSharingViolation || st == statusCannotDelete || st == statusAccessDenied) {
				if n := killLockers(full); n > 0 {
					e.killed.Add(int64(n))
					time.Sleep(25 * time.Millisecond)
					if st = try(); st == statusSuccess {
						e.fileDone(fe)
						return
					}
					continue
				}
			}
			time.Sleep(time.Duration(15*(i+1)) * time.Millisecond)
			if st = try(); st == statusSuccess {
				e.fileDone(fe)
				return
			}
		}
	}
	// 旧式 Win32 兜底（注意：走这条路说明句柄删除始终没成功，文件可能没被完整粉碎）
	if e.legacyDelete(full, fe) {
		e.fileDone(fe)
		return
	}
	if e.opts.Power && scheduleDeleteOnReboot(full) {
		e.reboot.Add(1)
		e.markRebootInsideVanish(full)
		return
	}
	e.recordFail(full, first)
}

func (e *Engine) fileDone(fe *fileEnt) {
	e.files.Add(1)
	if fe.regular {
		e.bytes.Add(fe.size)
		if e.shredOn() && fe.size > 0 {
			e.shredded.Add(1)
		}
	}
}

func (e *Engine) absDone(regular bool, size int64) {
	e.files.Add(1)
	if regular {
		e.bytes.Add(size)
		if e.shredOn() && size > 0 {
			e.shredded.Add(1)
		}
	}
}

// deleteRootAbs 删除顶层文件/符号链接/联接点。
func (e *Engine) deleteRootAbs(p string) {
	defer func() {
		e.rootsLeft.Add(-1)
		e.rootsWG.Done()
	}()
	if e.canceled.Load() {
		return
	}
	plan := e.shredPlan()
	info, ierr := os.Lstat(p)
	regular := ierr == nil && info.Mode().IsRegular()
	isDir := ierr == nil && info.IsDir()
	size := int64(0)
	if regular {
		size = info.Size()
	}
	// 超级粉碎：先随机改名
	if len(plan) > 0 && e.opts.SuperShred && regular && size > 0 {
		if np, ok := randomSiblingPath(p); ok {
			p = np
		}
	}
	access := uint32(ntDelete | ntSync | ntReadAttrs)
	shred := len(plan) > 0 && regular && size > 0
	if shred {
		access |= ntWriteData
	}
	options := uint32(optOpenReparse | optBackupIntent | optSyncNoAlert)
	super := len(plan) > 0 && e.opts.SuperShred
	shredded := false
	doShred := func(nh uintptr, direct bool) {
		if !shred || shredded {
			return
		}
		shredded = true
		if super {
			e.wipeADS(nh, 0, nil, p, true)
		}
		if size >= bigShredThreshold && e.shredBig(p, size, plan) {
			e.shredBytes.Add(size)
			return
		}
		if e.shredHandle(nh, size, plan, direct) {
			e.shredBytes.Add(size)
		}
	}
	try := func() uint32 {
		opts := options
		if super {
			opts |= optWriteThrough | optSequential
		}
		nh, st := ntOpenAbs(ntPathOf(p), access, ntShareAll, opts)
		direct := super
		if st == statusInvalidParameter && super {
			nh, st = ntOpenAbs(ntPathOf(p), access, ntShareAll, options)
			direct = false
		}
		if st != statusSuccess {
			return st
		}
		doShred(nh, direct)
		st = ntSetDisposition(nh, false)
		ntClose(nh)
		return st
	}
	st := try()
	if st == statusSuccess {
		e.absDone(regular, size)
		return
	}
	if e.canceled.Load() {
		return
	}
	if st == statusObjectNameNotFound || st == statusNoSuchFile || st == statusObjectNameInvalid {
		// 目标不存在：直接记失败，不要去安排“重启后删除”之类的兜底
		e.recordFail(p, st)
		return
	}
	first := st
	if e.opts.Power {
		clearAttributes(p)
		if st = try(); st == statusSuccess {
			e.absDone(regular, size)
			return
		}
		if st == statusAccessDenied || st == statusCannotDelete || st == statusSharingViolation || st == statusPrivilegeNotHeld {
			if setOwnerAndDacl(p) {
				if st = try(); st == statusSuccess {
					e.absDone(regular, size)
					return
				}
			}
		}
	}
	if st == statusSharingViolation || st == statusAccessDenied || st == statusCannotDelete || st == statusDeletePending {
		for i := 0; i < 3; i++ {
			if e.canceled.Load() {
				return
			}
			if e.opts.Power && (st == statusSharingViolation || st == statusCannotDelete || st == statusAccessDenied) {
				if n := killLockers(p); n > 0 {
					e.killed.Add(int64(n))
					time.Sleep(25 * time.Millisecond)
					if st = try(); st == statusSuccess {
						e.absDone(regular, size)
						return
					}
					continue
				}
			}
			time.Sleep(time.Duration(15*(i+1)) * time.Millisecond)
			if st = try(); st == statusSuccess {
				e.absDone(regular, size)
				return
			}
		}
	}
	fe := &fileEnt{isDir: isDir}
	if e.legacyDelete(p, fe) {
		e.absDone(regular, size)
		return
	}
	if e.opts.Power && scheduleDeleteOnReboot(p) {
		e.reboot.Add(1)
		e.markRebootInsideVanish(p)
		return
	}
	e.recordFail(p, first)
}

// ---------- 粉碎 ----------

// shredHandle 在已打开句柄上按 plan 逐遍覆写整个文件。
// direct=true 表示句柄是写穿透（FILE_WRITE_THROUGH）打开的：每次 WriteFile 返回时数据已落到存储，
// 不需要再单独 FlushFileBuffers；direct=false 时每遍结束显式 Flush（每遍强制落盘）。
func (e *Engine) shredHandle(h uintptr, size int64, plan []shredPattern, direct bool) bool {
	if len(plan) == 0 || size <= 0 {
		return false
	}
	ctx := e.shredPool.Get().(*shredCtx)
	ctx.reseed()
	defer e.shredPool.Put(ctx)
	handle := windows.Handle(h)
	for _, pat := range plan {
		if e.canceled.Load() {
			return false
		}
		if _, err := windows.Seek(handle, 0, io.SeekStart); err != nil {
			return false
		}
		rem := size
		for rem > 0 {
			n := int64(shredChunkBuf)
			if n > rem {
				n = rem
			}
			buf := ctx.ensure(int(n))
			ctx.fill(pat, buf)
			var written uint32
			if err := windows.WriteFile(handle, buf, &written, nil); err != nil || written == 0 {
				return false
			}
			rem -= int64(written)
		}
		if e.opts.SuperShred && !direct {
			if err := windows.FlushFileBuffers(handle); err != nil {
				return false
			}
		}
	}
	return true
}

// shredBig 大文件分片并行覆写：把 [0,size) 切成若干片，每片一个协程、各自打开写穿透句柄、
// 各自顺序覆写各遍；写穿透保证每个 WriteFile 返回即落盘，不再额外等 FlushFileBuffers。
// 单片打开失败（个别文件系统不支持写穿透）时退回普通缓冲句柄并在每遍后 Flush。
func (e *Engine) shredBig(full string, size int64, plan []shredPattern) bool {
	if len(plan) == 0 || size < bigShredThreshold {
		return false
	}
	workers := e.threads
	if workers < 2 {
		workers = 2
	}
	if workers > maxShredSubworkers {
		workers = maxShredSubworkers
	}
	chunks := int((size + bigShredPiece - 1) / bigShredPiece)
	if chunks < 2 {
		return false
	}
	if chunks > workers {
		chunks = workers
	}
	ptr, err := windows.UTF16PtrFromString(extPathOf(full))
	if err != nil {
		return false
	}
	chunkSize := (size + int64(chunks) - 1) / int64(chunks)
	for _, pat := range plan {
		var wg sync.WaitGroup
		var failed atomic.Bool
		for idx := 0; idx < chunks; idx++ {
			start := int64(idx) * chunkSize
			if start >= size {
				break
			}
			end := start + chunkSize
			if end > size {
				end = size
			}
			wg.Add(1)
			go func(start, end int64) {
				defer wg.Done()
				hs, err := windows.CreateFile(ptr, windows.GENERIC_WRITE,
					windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
					nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_WRITE_THROUGH|windows.FILE_FLAG_SEQUENTIAL_SCAN, 0)
				direct := true
				if err != nil {
					hs, err = windows.CreateFile(ptr, windows.GENERIC_WRITE,
						windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
						nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_SEQUENTIAL_SCAN, 0)
					direct = false
					if err != nil {
						failed.Store(true)
						return
					}
				}
				defer windows.CloseHandle(hs)
				if _, err := windows.Seek(hs, start, io.SeekStart); err != nil {
					failed.Store(true)
					return
				}
				ctx := e.shredPool.Get().(*shredCtx)
				ctx.reseed()
				defer e.shredPool.Put(ctx)
				rem := end - start
				for rem > 0 {
					if e.canceled.Load() {
						failed.Store(true)
						return
					}
					n := int64(shredChunkBuf)
					if n > rem {
						n = rem
					}
					buf := ctx.ensure(int(n))
					ctx.fill(pat, buf)
					var w uint32
					if err := windows.WriteFile(hs, buf, &w, nil); err != nil || w == 0 {
						failed.Store(true)
						return
					}
					rem -= int64(w)
				}
				if e.opts.SuperShred && !direct {
					if err := windows.FlushFileBuffers(hs); err != nil {
						failed.Store(true)
					}
				}
			}(start, end)
		}
		wg.Wait()
		if failed.Load() || e.canceled.Load() {
			return false
		}
	}
	return true
}

// wipeADS 超级粉碎附加能力：把文件携带的备用数据流（如 ":Zone.Identifier:$DATA"）随机覆写后逐个删除，
// 避免主流被粉碎后残留隐藏流。任何失败都静默忽略，不影响主文件的粉碎与删除。
// fileH 是已打开的主文件句柄；parentH/name16 用于目录内相对打开；isAbs 时用 absPath 拼流名绝对打开。
func (e *Engine) wipeADS(fileH, parentH uintptr, name16 []uint16, absPath string, isAbs bool) {
	streams := ntQueryStreams(fileH)
	if len(streams) == 0 {
		return
	}
	for _, st := range streams {
		if e.canceled.Load() {
			return
		}
		nm := st.name
		if nm == "" || nm == "::$DATA" || nm == ":$DATA" {
			continue
		}
		access := uint32(ntWriteData | ntReadAttrs | ntSync | ntDelete)
		options := uint32(optFileOnly | optBackupIntent | optSyncNoAlert | optOpenReparse | optWriteThrough)
		var sh uintptr
		var status uint32
		if isAbs {
			sh, status = ntOpenAbs(ntPathOf(absPath+nm), access, ntShareAll, options)
		} else {
			u, err := windows.UTF16FromString(nm)
			if err != nil || len(u) < 2 {
				continue
			}
			rel := make([]uint16, 0, len(name16)+len(u))
			rel = append(rel, name16...)
			rel = append(rel, u[:len(u)-1]...)
			sh, status = ntOpenRelative16(parentH, rel, access, ntShareAll, options)
		}
		if status != statusSuccess {
			continue
		}
		if st.size > 0 {
			e.shredHandle(sh, st.size, []shredPattern{patRand}, true)
		}
		ntSetDisposition(sh, false)
		ntClose(sh)
	}
}

// randomToken 生成 n 字节随机数的十六进制串（用于超级粉碎前的随机改名）。
func randomToken(n int) string {
	b := make([]byte, n)
	if _, err := crand.Read(b); err != nil {
		x := uint64(time.Now().UnixNano()) | 1
		for i := range b {
			x ^= x << 13
			x ^= x >> 7
			x ^= x << 17
			b[i] = byte(x >> 24)
		}
	}
	return hex.EncodeToString(b)
}

// renameForShred 把目录 dirFull 下的文件 oldName 改名为随机名，返回新名字的 UTF-16 切片。
func renameForShred(dirFull string, oldName []uint16) ([]uint16, bool) {
	base := windows.UTF16ToString(oldName)
	for i := 0; i < 3; i++ {
		nn := "smx_" + randomToken(12)
		src, e1 := windows.UTF16PtrFromString(extPathOf(joinWin(dirFull, base)))
		dst, e2 := windows.UTF16PtrFromString(extPathOf(joinWin(dirFull, nn)))
		if e1 != nil || e2 != nil {
			return nil, false
		}
		if windows.MoveFileEx(src, dst, 0) == nil {
			u, err := windows.UTF16FromString(nn)
			if err != nil || len(u) < 2 {
				return nil, false
			}
			return u[:len(u)-1], true
		}
	}
	return nil, false
}

// randomSiblingPath 把顶层文件改名为同目录随机名，返回新路径。
func randomSiblingPath(p string) (string, bool) {
	dir := dirOf(p)
	if dir == "" {
		return p, false
	}
	for i := 0; i < 3; i++ {
		np := joinWin(dir, "smx_"+randomToken(12))
		src, e1 := windows.UTF16PtrFromString(extPathOf(p))
		dst, e2 := windows.UTF16PtrFromString(extPathOf(np))
		if e1 != nil || e2 != nil {
			return p, false
		}
		if windows.MoveFileEx(src, dst, 0) == nil {
			return np, true
		}
	}
	return p, false
}

func (e *Engine) register(h uintptr) {
	e.mu.Lock()
	e.live[h] = struct{}{}
	e.mu.Unlock()
}

func (e *Engine) unregister(h uintptr) {
	e.mu.Lock()
	delete(e.live, h)
	e.mu.Unlock()
}

func (e *Engine) closeAllLive() {
	e.mu.Lock()
	for h := range e.live {
		ntClose(h)
	}
	e.live = map[uintptr]struct{}{}
	e.mu.Unlock()
}

func (e *Engine) recordFail(path string, code uint32) {
	path = e.unrename(path)
	e.recordFailMsg(path, ntStatusText(code))
	e.mu.Lock()
	if n := len(e.fails); n > 0 && e.fails[n-1].Path == path {
		e.fails[n-1].Code = code
	}
	e.mu.Unlock()
}

func (e *Engine) recordFailMsg(path, reason string) {
	path = e.unrename(path)
	e.failed.Add(1)
	e.mu.Lock()
	if len(e.fails) < 400 {
		e.fails = append(e.fails, Failure{Path: path, Reason: reason})
	} else {
		e.failExtra++
	}
	e.mu.Unlock()
}

// markRebootInsideVanish 标记某个被改名隐藏的目标里有子项已安排到重启后删除：
// finish 时该目标保留改名后的名字（重启删除项引用的是改名后的路径），其它目标照常还原。
func (e *Engine) markRebootInsideVanish(p string) {
	lp := strings.ToLower(p)
	e.mu.Lock()
	for i := range e.vanished {
		k := strings.ToLower(e.vanished[i].now)
		if strings.HasPrefix(lp, k) && (len(lp) == len(k) || lp[len(k)] == '\\') {
			e.vanished[i].reboot = true
		}
	}
	e.mu.Unlock()
}

// unrename 把内部使用的改名后路径（.~sm_xxx\...）翻译回用户原本看到的路径，失败报告里不出现临时名。
func (e *Engine) unrename(p string) string {
	lp := strings.ToLower(p)
	e.mu.Lock()
	list := e.vanished
	e.mu.Unlock()
	for _, v := range list {
		k := strings.ToLower(v.now)
		if strings.HasPrefix(lp, k) && (len(p) == len(k) || p[len(k)] == '\\') {
			return v.orig + p[len(k):]
		}
	}
	return p
}

// Cancel 请求中止：停止派发新任务、唤醒全部工作协程；已打开句柄在协程退出后统一释放。
func (e *Engine) Cancel() {
	e.cancelOnce.Do(func() {
		e.canceled.Store(true)
		close(e.cancelCh)
		if e.q != nil {
			e.q.close()
		}
		go e.finish()
	})
}

func (e *Engine) finish() {
	e.finishOnce.Do(func() {
		if e.q != nil {
			e.q.close()
		}
		e.workersWG.Wait()
		e.closeAllLive()
		e.restoreVanished()
		e.endT.Store(time.Now().UnixNano())
		e.done.Store(true)
		close(e.doneCh)
	})
}

func (e *Engine) restoreVanished() {
	e.mu.Lock()
	list := e.vanished
	e.mu.Unlock()
	for _, v := range list {
		if v.reboot {
			continue // 改名后的路径已写进 PendingFileRenameOperations，不能改回去
		}
		src, err1 := windows.UTF16PtrFromString(extPathOf(v.now))
		dst, err2 := windows.UTF16PtrFromString(extPathOf(v.orig))
		if err1 == nil && err2 == nil {
			windows.MoveFileEx(src, dst, 0)
		}
	}
}

// Snapshot 返回当前进度快照，供界面轮询。
func (e *Engine) Snapshot() StatView {
	now := time.Now()
	end := e.endT.Load()
	var elapsed time.Duration
	if end != 0 {
		elapsed = time.Duration(end - e.start.UnixNano())
	} else if !e.start.IsZero() {
		elapsed = now.Sub(e.start)
	}
	sv := StatView{
		Files:      e.files.Load(),
		Dirs:       e.dirs.Load(),
		Bytes:      e.bytes.Load(),
		Failed:     e.failed.Load(),
		Reboot:     e.reboot.Load(),
		Killed:     e.killed.Load(),
		Shredded:    e.shredded.Load(),
		ShredBytes:  e.shredBytes.Load(),
		Super:       e.opts.SuperShred,
		Targets:     e.targets,
		TargetsLeft: int(e.rootsLeft.Load()),
		Elapsed:    elapsed,
		Active:     e.activeWorkers.Load(),
		PendingOps: e.pendingOps.Load(),
		DoneOps:    e.doneOps.Load(),
		Done:       e.done.Load(),
		Canceled:   e.canceled.Load(),
		Threads:    e.threads,
	}
	e.mu.Lock()
	if len(e.fails) > 0 {
		sv.Fails = make([]Failure, len(e.fails))
		copy(sv.Fails, e.fails)
	}
	e.mu.Unlock()
	return sv
}
