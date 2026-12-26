# 瞬灭 ShunMie 1.4.0

**极速 · 强力 · 彻底 的 Windows 文件 / 文件夹删除器**

单文件 `ShunMie.exe`（约 2.1 MB，纯原生 syscall，无 cgo、无 .NET、无 VC 运行库），
拖入即删、右键即删、点完立刻从原位置消失；删不掉就夺权、杀占用进程、安排重启后删除；需要时先粉碎覆写再删。

> 参考对象：[hxqdxz/e-fastdel](https://github.com/hxqdxz/e-fastdel)（v2.2.2）。
> 该仓库为**闭源**（仅 README / CHANGELOG / 截图 / Releases 二进制），因此本项目是按其公开说明与二进制行为逐项对标后，用 Go 从零重写的“加强版”，并非其源码分支。

![主界面](screenshots/01_idle.png)

---

## 1. 相比 e-fastdel 强在哪

| 能力 | e-fastdel 2.2.2（公开说明 / 实测） | 瞬灭 1.4.0 |
|---|---|---|
| 删除流程 | 两遍：**先扫描**再删文件、再删目录、收尾 | **单遍流式**：枚举即删，没有预扫描阶段 |
| 删除内核 | Win32 删除 API + 重启删除 | **原生 NT 系统调用**：`NtCreateFile`（父目录句柄 + 相对名，`FILE_OPEN_FOR_BACKUP_INTENT`）→ `NtQueryDirectoryFile` → `NtSetInformationFile(FileDispositionInformationEx)`，标志位按系统能力 `0x13 → 0x17 → 0x03 → 0x01`（class 64）→ class 13 自动降级并缓存 |
| 目录递归 | 逐层处理 | **整棵子树一次删完**：子目录用父目录句柄 + 相对名直接打开递归，不依赖路径；若 NT 打不开某目录，自动用旧式 Win32 API 递归兜底整棵子树 |
| 长路径 | 常规 API | 相对父目录句柄打开，**不拼全路径，直接绕过 MAX_PATH**（>260 字符深路径可删） |
| 只读 / 隐藏 / 系统属性 | 逐项清属性 | 争取在 disposition 标志里直接忽略只读，失败再走慢路径 |
| 并发模型 | 多线程 + 自底向上分组 + 批量枚举 / FileId 排序 | **无锁任务队列 + 工作窃取 + 默认 64 路并发**：大目录按 64 个一批拆出去给其他协程并行删；小目录（≤160 项）内联删；目录用引用计数，归零即自底向上收尾 |
| “点完立刻消失” | 宣传语 | **立即隐藏**：顶层目标先被改名为同目录 `.~sm_xxxxxxxx`，资源管理器里瞬间消失；**取消 / 失败自动改回原名**（含其中未删内容）；期间若有重启删除项则保持不回改，避免 PendingFileRenameOperations 失效 |
| 夺权 | SeBackup / SeRestore / SeTakeOwnership / SeDebug + `SetNamedSecurityInfoW` | 同样启用全部特权；抢占 OWNER + 置空 DACL |
| 占用文件处理 | 失败后重启删除 | **Restart Manager 定位占用进程 → `TerminateProcess`**（过滤系统关键进程名，不误杀）→ 短重试 → 旧式 `DeleteFileW/RemoveDirectoryW` → `MoveFileExW(MOVEFILE_DELAY_UNTIL_REBOOT)` → 才记为失败 |
| 粉碎覆写 | 未在公开说明中提及 | **默认史诗粉碎**：`0x00 → 0xFF → 随机 → 0x00 → 随机` **五遍**覆写（xoshiro256** 随机源，每次取用前 `crypto/rand` 重播种）+ **写穿透直写落盘**（`FILE_WRITE_THROUGH`，免去单独 Flush 往返）+ 删除前随机改名 `smx_<24hex>` + **清除备用数据流 ADS**；≥8 MB 文件自动 **16 路分片并行**（每片独立写穿透句柄，16 MB 覆写块）；**删除引擎默认 64 路并发工作协程**；可切「快速粉碎」或关闭 |
| 取消 | 支持 | 支持，**秒级中止**；改名自动还原，已删内容不回滚 |
| 失败报告 | 界面计数 | **一键「复制报告」**：状态、目标、文件/文件夹数、释放空间、用时、平均速度、粉碎数、结束进程数、重启删除数、失败明细、被跳过列表 |
| 右键菜单 | `MultiSelectModel=Player` 多选（每个项目各起一次进程） | `MultiSelectModel=Document`：**多选只启动一个进程一次性处理全部项目**，只弹一次 UAC（文件 `*` + 文件夹 `Directory`） |
| 重启后删除 | `MoveFileExW` | 同，且能随被占用的子项把整条父链一起安排 |
| 界面 | Win32 GDI 自绘 | 纯 Win32 GDI 自绘：深色现代风格、DPI 感知（Per-Monitor V2，逻辑画布 760×560 矢量缩放）、DWM 暗色标题栏与圆角、悬停提示、中文界面；**防误触确认**：拖入/选择/右键后弹出「瞬灭 · 确认删除」列出目标，默认焦点在「否」，点「是」才开始；无不可恢复警告文字；删除中关窗直接中止退出 |
| 系统保护 | 未在公开说明中提及 | **不做任何路径拦截**（1.3.0 起取消硬保护，删除力度优先）：任何文件/文件夹都交给引擎处理，删不掉会如实报原因 |
| 命令行 | `--nogui`、`--probe`、`--retry` 等 | `--nogui`、`--delete`、`--install`、`--uninstall`、`--silent`、`--shred`、`--super-shred`、`--no-shred`、`--no-power`、`--no-vanish`、`--no-kill`、`--no-menu`、`--no-shortcut`、`--dir=`、`--threads=`、`--cancel-after=` |
| 安装 | 独立 setup.exe（另有一个 portable.exe） | **一个 exe 既是便携版又是安装程序**（界面内「安装到系统」或 `--install`），带右键菜单、开始菜单快捷方式、系统「应用和功能」卸载项、完整卸载 |
| 体积 | portable ≈ 0.40 MB | ≈ 2.1 MB（Go 静态二进制，无任何外部依赖） |
| WinPE / WinRE | 支持 | 支持（不依赖 .NET / VC / 安装包；DWM 相关调用缺失时自动跳过） |

实测（**Wine 6 环境相对对比，不代表 Windows 实机数字**）：同一棵 2 425 项的测试树，`瞬灭` 约 8.0 s（约 300 项/秒），`e-fastdel --nogui` 自报 11.25 s（扫描 7.56 s + 删文件 2.87 s + 删目录 0.81 s）；`cmd rd /s /q` 5.2 s 但剩 2 395 项没删掉。`瞬灭` 的优势主要来自省掉扫描阶段——Wine 下 wineserver 是串行瓶颈，线程数 8/16/32 差别很小；真实 Windows 实机上多线程与原生 NT 调用的收益会更大（待实机验证）。

---

## 2. 界面

| 空闲 | 删除中 |
|---|---|
| ![空闲](screenshots/01_idle.png) | ![删除中](screenshots/02_deleting.png) |

| 删除完成 | 安装到系统 | 安装完成 |
|---|---|---|
| ![完成](screenshots/03_done.png) | ![安装](screenshots/04_install.png) | ![已安装](screenshots/05_installed.png) |

- **拖放**：把任意多个文件 / 文件夹拖进窗口（或拖到 exe 图标上）即开始删除；删除不进回收站、没有二次确认，但可随时取消。
- **右键**：安装后在任意文件 / 文件夹上点右键 →「瞬灭删除」，支持框选多个一次处理。
- **四个开关**（自动保存到 `HKCU\Software\ShunMie`）：
  - **强力模式**（默认开）：夺权、杀占用进程、安排重启后删除、旧式 API 递归兜底；
  - **粉碎覆写**（默认开）：快速粉碎——强随机数据单遍覆写（64 KB→16 MB 自适应块，不等待落盘）；
  - **超级粉碎**（默认开，即「史诗粉碎」）：`0x00 → 0xFF → 随机 → 0x00 → 随机` 五遍覆写，句柄以**写穿透**（`FILE_WRITE_THROUGH | FILE_SEQUENTIAL_ONLY`）打开，WriteFile 返回即落盘；删除前随机改名（`smx_<24hex>`）；顺带把文件上的**备用数据流（ADS，如 Zone.Identifier）随机覆写后删除**；≥8 MB 的文件自动切成 64 MB 分片、最多 16 个协程并行覆写（单片不支持写穿透时自动退回缓冲句柄 + 每遍 Flush）；关闭它会退回快速粉碎；
  - **默认即最强**：注册表 `HKCU\Software\ShunMie\Rev` 版本号为 3 及以上才沿用你手动改过的开关；旧版存档或首次运行一律按史诗级默认（四开关全开）；
  - **立即隐藏**（默认开）：先把顶层目标改名，瞬间从原位置消失。
- **防误触确认**：拖入 / 选择 / 右键后弹出「瞬灭 · 确认删除」，列出目标（最多 8 条 + 其余计数），**默认按钮是「否」**，点「是」才真正开始删除与粉碎；也没有“删除不可恢复 / 不进入回收站”之类警告文字；删除过程中关闭窗口直接中止并还原改名退出。
- **删除过程中**：实时显示已删项目数 / 释放空间 / 进度 / 文件数 / 文件夹数 / 速度 / 用时；有失败、重启删除、结束进程、粉碎时在下方按类别提示并列出前 3 条失败路径。
- **取消**：点「取消删除」秒级中止并还原；若卡住可点「强制退出」。
- **关闭窗口时若正在删**：弹确认框（默认按钮为“否”）。
- **完成页**：大数字汇总 + 「复制报告」+「再删一批」。
- **安装页**：安装位置（默认 `%ProgramFiles%\ShunMie`，可浏览修改）+ 三个选项（右键菜单 / 开始菜单 / 卸载列表），「立即安装」一键完成。

---

## 3. 使用

### 图形界面
双击 `ShunMie.exe` → 拖入文件/文件夹，或点「选择文件…」「选择文件夹…」。
exe 内嵌 `requireAdministrator` 清单，启动时 Windows 会请求一次 UAC 提权。

### 安装到系统（右键菜单 + 开始菜单 + 卸载项）
- 界面内：主界面右下角「安装到系统（右键菜单）」→「立即安装」；
- 命令行：`ShunMie.exe --install [--silent] [--dir=安装目录] [--no-menu] [--no-shortcut]`；
- 卸载：设置 → 应用 →「瞬灭删除」→ 卸载；或 `ShunMie.exe --uninstall [--silent]`（从安装目录运行时自动延迟自删）。

写入的内容：
- `HKLM\Software\Classes\*\shell\ShunMie` 与 `HKLM\Software\Classes\Directory\shell\ShunMie`
  （默认值“瞬灭删除”，`Icon=<exe>,0`，`MultiSelectModel=Player`，`command="<exe>" --delete "%1"`）
- `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\ShunMie`（名称、版本、发布者、图标、安装目录、卸载/静默卸载命令、大小、NoModify/NoRepair）
- 开始菜单快捷方式「瞬灭」与「卸载瞬灭」

### 命令行
```
ShunMie.exe                                打开主界面
ShunMie.exe <文件或文件夹>...               直接开始删除（图形界面）
ShunMie.exe --delete <路径>...              同上（右键菜单使用）
ShunMie.exe --nogui [选项] <路径>...         纯命令行：进度 + 汇总，返回码 0 成功 / 2 部分失败或被拒 / 3 已中止 / 5 安装失败
ShunMie.exe --install [--silent] [--dir=D]  安装
ShunMie.exe --uninstall [--silent]          卸载
选项（默认即史诗粉碎）: --no-shred  --shred  --no-super-shred  --no-power  --no-vanish  --no-kill  --threads=N  --cancel-after=毫秒  --version  --help
环境变量: SHUNMIE_THREADS（并行工作协程数，默认 64，夹在 8~64）
```
`--nogui` 例如：
```
ShunMie.exe --nogui --shred --threads=16 "D:\build\out" "D:\temp\cache"
ShunMie.exe --nogui --super-shred "D:\机密资料"
```

---

## 4. 删除引擎（HyperCore）工作方式

1. **准备**：规范化路径（去引号、还原 `\\?\`、`GetFullPathNameW`、去尾斜杠）→ 硬保护检查 → 不存在则跳过 → 立即隐藏（可选，对非重解析点的顶层目录改名 `.~sm_<8hex>`）。
2. **启动**：**默认 64 个并发工作协程**（`--threads=N` / `SHUNMIE_THREADS` 可在 8~64 调整）+ 无界任务队列（互斥量 + 条件变量 + 切片），工作线程之间可“窃取”大目录拆出来的批次。
3. **单遍流式**：每个目录用 `NtQueryDirectoryFile(FileFullDirectoryInformation, 256 KB 缓冲)` 批量枚举；子项不拼全路径，而是以**父目录句柄 + 相对 UTF-16 名**调 `NtCreateFile`，随即 `NtSetInformationFile` 置删除位，关句柄即生效。目录引用计数归零时 `finalizeDir` 自底向上尝试 `FileDispositionInformationEx(DIRECTORY)` 删除目录并继续沿父链收尾。
4. **慢路径兜底**（删除位失败时）：清属性 → 夺权（SeTakeOwnership + 置空 DACL）→ 若为占用：Restart Manager 找占用进程 → `TerminateProcess`（过滤 `criticalProcs`：System、smss、csrss、wininit、winlogon、services、lsass、svchost、explorer、dwm、字体缓存等）→ 短暂重试 → 旧式 `DeleteFileW`/`RemoveDirectoryW` → `MoveFileExW(MOVEFILE_DELAY_UNTIL_REBOOT)`（整条父链）→ 记失败。
   **目录级兜底**（1.1.1 新增）：若某个目录 NT 打不开（任何状态码），强力模式下直接用 `FindFirstFileW` + `DeleteFileW` + `RemoveDirectoryW` 递归清空整棵子树并删掉该目录，不会出现“里面的文件删了、子文件夹留着、还得再点进去删”的半截结果。
5. **粉碎**：打开时额外请求 `FILE_WRITE_DATA`。每个粉碎协程持有独立的按需缓冲（64 KB → 16 MB）+ xoshiro256** 随机状态（每次取用前用 crypto/rand 重播种 32 字节）。
   - 快速粉碎：强随机数据单遍顺序覆写，不等落盘；
   - 史诗粉碎（默认）：`0x00 → 0xFF → 随机 → 0x00 → 随机` 五遍；句柄带 `FILE_WRITE_THROUGH`，每次 `WriteFile` 返回即已写透到存储，无需再发 `FlushFileBuffers`；删除前随机改名；`wipeADS` 调 `NtQueryInformationFile(FileStreamInformation)` 列出备用数据流并逐个随机覆写+删除；≥8 MB 文件 `shredBig` 切成 ≤64 MB 分片、最多 16 协程并行（每片独立写穿透 `CreateFile` + `Seek` + 写；不支持写穿透则退回缓冲 + 每遍 Flush）。
6. **取消**：置标志、关闭队列、等待工作线程退出、关闭所有在途句柄、还原改名，几毫秒~几百毫秒内完成。
7. **统计**：`Snapshot()` 供界面 33 ms 轮询（文件/目录/字节/失败/重启删除/结束进程/粉碎/用时/活跃与待办队列/失败明细）。

---

## 5. 安全边界

**1.3.0 起已取消所有路径级硬保护**（`safety.go` 的 `protectedReason` 直接返回空）：盘根、`Windows`、`System32`、`Program Files`、`Users` 根、保留文件名等都不再拦截，路径规范化后直接交给引擎处理；目标不存在时 CLI 记为失败并返回 2。

> 这是一个**不设限**的强力删除工具：请只在你自己确认要删的数据上使用；界面唯一的防误触手段是开始前的「确认删除」弹窗（默认按钮为「否」）。

---

## 6. 系统要求

- Windows 10 1809+ / Windows 11 x64（WinPE / WinRE x64 亦可）；
- 管理员权限（清单自动请求；不提升可打开界面但安装与部分强删能力受限）；
- 无需 .NET、VC 运行库或任何安装包。

## 7. 仓库结构与构建

- `src/`：Go 源码（`shunmie` 模块）与 `winres/` 资源、`rsrc_windows_amd64.syso`
- `release/`：编译好的 `ShunMie.exe` 与完整包 `ShunMie-1.4.0-win64.zip`
- `screenshots/`：界面截图

```
cd src
GOTOOLCHAIN=local GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -ldflags "-s -w -H=windowsgui" -o ShunMie.exe .
```

源码位于仓库 `src/`（Go，模块名 `shunmie`，仅依赖 `golang.org/x/sys/windows`）：
`nt.go`（NT 绑定与原子删除）· `engine.go`（HyperCore 引擎）· `winutil.go`（特权/夺权/Restart Manager/杀进程）· `safety.go`（硬保护）· `fmtutil.go` · `main.go`（CLI）· `gdi.go`（Win32/GDI 绑定与绘图）· `paint.go`（各状态绘制）· `gui.go`（窗口/消息/交互）· `dialogs.go`（多选文件/选文件夹）· `install.go`（安装/卸载/快捷方式/自删）· `winres/`（图标、清单、版本信息）。

```
GOTOOLCHAIN=local GOOS=windows GOARCH=amd64 CGO_ENABLED=0 \
  go build -ldflags "-s -w -H=windowsgui" -o ShunMie.exe .
```
（清单与图标通过 `rsrc_windows_amd64.syso` 嵌入：`requireAdministrator`、Per-Monitor V2 DPI、longPathAware、版本信息。）

## 8. 验证情况（如实说明）

已在 Linux + **Wine 6** 下实际跑通并截图验证：
- 图形界面：空闲 / 拖动悬停 / 开关持久化 / 删除中实时刷新 / 取消删除 / 完成页 / 「复制报告」进剪贴板 / 关闭时确认框（选“是”后中止并**还原改名**）/ 安装页 / 安装完成页；
- 安装：复制自身到 `C:\Program Files\ShunMie`、写入右键菜单（文件 + 文件夹）与卸载项、创建开始菜单两个 `.lnk`、卸载（含从安装目录运行时的延迟自删）后注册表/快捷方式/目录全部清理；
- 引擎（1.4.0）：默认 64 路并发工作协程（8~64 可调）、大文件分片子协程上限 16 —— 本轮环境里 Wine 已被回收，未做 Wine 运行时回归，仅完成交叉编译与静态检查，需真机验证；
- 引擎（1.3.0）：默认（史诗粉碎）跑 1 075 项树 0 残留、903 个文件完成五遍覆写；778 项含 60 MB 大文件的树 0 残留；`C:\pagefile.sys`（原受保护保留名）不再被拒绝、按“路径不存在”如实记失败；图形界面：空闲页四开关全部默认开启、带目标启动时弹出「瞬灭 · 确认删除」对话框（默认焦点在「否」）、点「是」后正常删除至完成页（v1.3.0 截图）、安装页 / 已安装页与卸载清理通过；
- 引擎（1.2.0）：`--super-shred` 100 MB 大文件 + 嵌套子树（778 项）0 残留；1 375 项小文件树 `--super-shred` 0 残留；删除中直接关窗会立即中止、窗口退出、无 `.~sm_` 残留；
- 引擎（1.1.1）：嵌套子目录树 `C:\st2`（778 项、含 100 MB 大文件）`--super-shred` 0 残留、粉碎计数正确；1 500 文件树 `--shred` 0 残留；`--nogui` 与图形界面均删净整棵子树（含多层嵌套子文件夹）；四开关布局截图不溢出；
- 引擎（1.1.0）：7 675 项混合测试树（嵌套 120 层目录、6 000 平铺文件、只读文件、>260 字符深路径、空目录、中文/emoji/特殊字符名）删除干净 0 残留；`--cancel-after` 中止后原名还原、无残留改名；`--shred` 粉碎计数正确；被独占打开的文件 → 安排重启后删除、同目录其它文件正常删除；`C:\`、`C:\windows`、`C:\windows\system32`、`C:\Program Files` 均被拒绝。

**尚未在真实 Windows 实机验证**（Wine 不支持或无法模拟，需你实机自测）：
- `FileDispositionInformationEx` 各标志位（0x13 / POSIX / FORCE_IMAGE_SECTION_CHECK / IGNORE_READONLY）在真实 NTFS 上的行为（Wine 只走 class 13 降级档）；
- `FILE_OPEN_FOR_BACKUP_INTENT = 0x4000` 与 `FILE_OPEN_REPARSE_POINT` 在真实 Windows 上打开目录、递归删除子目录；
- `FILE_WRITE_THROUGH` 写穿透的加速幅度、`shredBig` 8 路分片在真实 NVMe/SATA 盘上的吞吐、`wipeADS` 在真实 NTFS 上清除备用数据流（Wine 的 ext4 前缀不支持 ADS，只走了跳过分支）、`MultiSelectModel=Document` 多选一次启动；
- Restart Manager 定位占用进程 + `TerminateProcess` 路径（Wine 无 rstrtmgr 服务）；
- UAC 提权后的拖放（`ChangeWindowMessageFilterEx` 已放行）、右键菜单真实弹出、DPI 150%/200% 缩放、开始菜单与「应用和功能」显示；
- 真实 Windows 上的绝对速度数字（Wine 数字仅作相对参考）。

## 9. 许可与致谢

- 瞬灭 ShunMie 1.4.0，发布者 ShunMie。
- 对标参考了 [e-fastdel](https://github.com/hxqdxz/e-fastdel) 的公开 README/CHANGELOG 与其二进制行为（其未开源，本项目不含其任何代码或资源；图标为本项目自制）。
- `ShunMie.exe` SHA-256：`166420625b544cb69c6f973aacdb6112ffd3a9fb17ec92af4f9ca9d06a4aa6bd`