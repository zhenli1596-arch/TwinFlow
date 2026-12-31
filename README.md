# TwinFlow 0.17.0 正式版

[使用说明](macos/TwinFlow-使用说明.txt) · [构建与离线测试](#构建与离线测试)

## 获取和更新

**要用 Windows 键鼠操作 Mac 锁屏，请将两端都更新到 0.17.0**。新开关默认关闭，保留原有配对、屏幕排列、亮屏授权和剪贴板选择。本版包含 0.16.1 的 Windows 边缘穿屏修复。

[GitHub Releases](https://github.com/zhenli1596-arch/TwinFlow/releases/latest) 提供已发布的版本。请确认两端版本支持双向控制。Mac 将 mac.zip 中的 TwinFlow.app 放入「应用程序」后打开，Windows 解压 TwinFlow-Windows.zip 后运行 TwinFlow.exe。请放在当前用户可写的位置。Mac 使用本地临时签名，Windows 程序未签名。

- 从 0.11.0 之前的版本升级后，请手动重新打开应用。多屏需要两端均为 0.10.0 或更高版本。对方使用 0.9 系列时仅在主屏之间穿屏，仍可校准尺寸。对方使用 0.8.0 时，沿用缩放后的桌面尺寸。与 0.7.0 连接时仍可使用整条边按比例跨屏。保留已有配对与剪贴板选择。从 0.6 系列首次启用双向控制，需要双方重新核对一次数字。
- 打开应用后约 8 秒自动查询 GitHub，也可从 Mac 菜单栏或 Windows 托盘右键菜单点「检查更新」。无需 GitHub 账号。连接 GitHub 会产生通常的网络请求，包括来源 IP 和客户端版本。键鼠、剪贴板、设备名与配对记录不随请求发送。离线仍可使用局域网功能。
- 仅在确认后下载当前平台的新版。程序先验证 Ed25519 签名和 SHA-256 摘要，再在原位置安装。从 0.11.0 开始，安装下一版后会自动重启，新版窗口初始化后清理与安装记录匹配的旧程序。对没有记录的备份，只识别内容完整的 0.10.1 官方包。只读目录、系统权限或文件占用可能阻止替换，此时可手动更新。
- 本地执行 `sh macos/package-flow.sh` 固定生成 `dist/TwinFlow/TwinFlow.app`、`TwinFlow-Windows.zip` 和使用说明。版本记录见 Git。自行构建的副本默认也查询本项目的发布页。

### Mac 开发者签名

将 Apple 签发的 **Developer ID Application** 签名身份安装到构建机的钥匙串，再把团队 ID 写入本机的 `.twinflow-signing/developer-team-id`。也可以在构建时设置 `TWINFLOW_DEVELOPER_TEAM_ID`。构建会验证应用标识和签名团队。指定团队后，如果钥匙串中缺少可用身份，构建会停止。未配置团队时使用本机测试的临时签名。

首次从临时签名换到 Developer ID 时，macOS 可能需要重新授权。后续版本请沿用同一个团队和应用标识。向其他用户分发前，按 [Apple 的说明](https://developer.apple.com/documentation/security/notarizing-macos-software-before-distribution)对 Mac 应用公证，再制作最终更新包。

## 双向键鼠和屏幕布局

两台电脑均可连接多块扩展屏。支持两台 Apple Silicon Mac、两台 Windows 11 x64 或一台 Mac 和一台 Windows。使用原生事件接口，无需安装驱动。Windows 使用 Raw Input 检测越界，SendInput 接收操作。Mac 使用 CGEvent 事件拦截和投递。键盘转发仅在已连接并主动跨屏时启用。

1. 首次配对时在 Windows 运行程序，在 Mac 点「开始共享」。只需一端发起。Windows 选择附近的电脑并点「配对」，Mac 使用「选择设备…」。也可输入对方的局域网 IPv4。确认是自己的设备且两端 8 位数字一致后，分别点「数字一致」。以后可自动重连。每端只保存一台设备，更换前在双方取消配对。
2. 连接后在 Mac 点「排列屏幕…」或在 Windows 直接拖动窗口中的任意一块屏幕。同一电脑上的各块屏幕沿用系统排列，拖动任一块会移动整组。两组自动贴合，绿线标出所有可穿过的相接外边缘。Mac 点「完成」或 Windows 松开鼠标，另一端同步保存。也可选择左、右、上、下把对方屏幕居中对齐。不同系统默认 Mac 在左，同系统默认首次接受配对的一方在左。TCP 连接角色随配对记录保存，双方都可以发起跨屏。
3. 松开按键和鼠标按钮，从任一相接的外边缘移出。同一电脑上的屏幕可照常互相移动。移回或在发起控制的键盘按 F12 即可归还。Mac 上可能需要 Fn + F12。两端同时越界时由首次接受配对的一端优先。锁屏、休眠或断开时结束控制。Windows 发送期间切换本机前台窗口也会归还控制。
4. Windows 最小化或点「×」收至托盘，Mac 关闭窗口后留在菜单栏。手动断开或停止共享可暂停连接。完全退出后停止监听及同步。无开机启动项。

### 换用另一套键鼠

例如 Windows 鼠标正在控制 Mac，明显移动 Mac 自己的鼠标、划动触控板或点按一下，就能接管 Mac。Windows 指针会回到出发屏幕的边缘内侧，双方各用自己的键鼠。反向操作相同。接管会释放远端仍按住的键和鼠标按钮，结束拖动和按键连发。

轻微抖动、单独滚动滚轮或按键不会触发接管。点击立即生效。移动按 180 毫秒内的净位移判断，门槛为 8 个本机输入单位。接管后有 300 毫秒防误穿时间。若一直顶着边缘，先向内移开或停一下再穿屏。正常沿边缘返回时仍可立即折返。

### 暂时各用各的

在 Mac 菜单栏或 Windows 托盘右键菜单选「暂停穿屏」。正在进行的跨屏控制会结束，两台电脑保持连接，已开启的剪贴板继续同步。暂停设置会保留到下次启动。在发起暂停的电脑选「恢复穿屏」即可。若两端都单独暂停过，需分别恢复。

旧版可以继续连接，只有升级后的接收端能识别本机接管。旧端无法显示对方的暂停状态，尝试越界时可能短暂切换后返回。屏幕重叠或未接壤时，还需调整排列才能穿屏。

### 游戏模式

在玩游戏的电脑上打开「游戏模式」。Mac 入口在「设备与屏幕」的共享选项和菜单栏，Windows 入口在主窗口和托盘右键菜单。开关默认关闭，两台电脑都要自动识别本机游戏时，分别打开即可。

- 当识别出的游戏在前台占满主屏或任一副屏时，TwinFlow 会结束当前跨屏控制，释放远端按键和鼠标按钮，暂停双向穿屏及边缘唤醒，保留连接与原来的剪贴板设置。普通窗口和后台游戏不会触发。
- 无边框全屏指游戏窗口隐藏标题栏和边框，铺满一块屏幕。TwinFlow 会检查窗口实际覆盖范围，同时参考应用的游戏类别、常见安装位置等线索。Windows 还会参考独占全屏状态。仅仅把网页或视频放到全屏通常不会触发。
- 如果游戏没有被识别，点「指定游戏…」→「添加游戏…」，在 Mac 选择游戏本身的 `.app`，在 Windows 选择游戏运行时的 `.exe`。选择启动器通常无法匹配另一个游戏进程。加入名单后仍需在前台全屏才生效。游戏移动位置后请重新添加。
- 在相同菜单里点「移除」只会删除手动匹配规则，不会删除游戏。自动识别仍然有效。游戏名单保存在本机，另一端只收到暂停或恢复信号。
- 用 Alt+Tab 或 ⌘Tab 切到桌面上的其他应用、退出全屏或关闭游戏后会自动恢复。若双方都在游戏中，需要两边都切出。手动选择的「暂停穿屏」仍需手动恢复。

### 锁屏时能做什么

亮屏和控制锁屏需要分别授权。两个开关默认关闭，只对当前配对生效，取消配对后清除。请只授权自己信任且能看管的电脑。任何能操作这台 Windows 的人都能在授权范围内向锁定的 Mac 发送键鼠输入。

| Mac 的设置 | 锁屏仍亮着 | 锁屏已熄灭，系统仍在运行 |
| --- | --- | --- |
| 都关闭 | 断开 | 断开 |
| 只允许对方唤醒本机 | 键鼠留在 Windows | 只请求亮屏 |
| 只允许 Windows 控制锁屏界面 | 可请求控制 | 先在 Mac 点亮屏幕 |
| 两项都开 | 可请求控制 | 请求亮屏，亮起后再尝试控制 |

**只需要亮屏**时，两端使用 0.14.0 或更高版本，在需要被唤醒的电脑上开启「允许对方唤醒本机」。Mac 在「设备与屏幕」或菜单栏设置，Windows 在主窗口或托盘右键菜单设置。Windows 被锁定时只支持请求亮屏。

**从 Windows 控制锁定的 Mac** 需要两端均为 0.17.0 或更高版本。

1. 先用 Mac 本机键鼠，在「设备与屏幕」的「共享选项」或菜单栏打开「允许 Windows 控制锁屏界面」。旧版 Windows 只能按原设置请求亮屏。
2. 确认两台电脑已连接，屏幕相接且穿屏未暂停。Mac 锁屏时会先结束原有控制。松开按键及鼠标按钮，从 Windows 屏幕内移到相接边缘，抵达后继续向外推一下。只碰到边缘不会触发。
3. Windows 边缘显示「等待中」时先不要打字。等到「Mac 锁屏 · F12 返回」，先移动指针，点进 Mac 登录框，确认焦点和输入法，再自行输入密码。请勿把密码填入 TwinFlow。移回 Windows 或按 F12 可退出。若请求未成功，先移回屏幕内再试，重复亮屏请求需间隔 10 秒。
4. Mac 解锁后会关闭这次连接，再按原设置重连。断线、切换用户、进入系统睡眠或双方都锁屏时，请先在本机恢复并解锁。

锁屏期间只保留原有的配对加密连接，不接受新连接，停止剪贴板同步、Mac 向外转发和常规心跳。输入只在新的控制请求获准后传递，等待时的按键不会补发。正在控制时每秒检查一次连接，失去回应约 3 秒后结束控制。不会记录键盘内容、代填密码、修改电源设置、阻止睡眠或发送网络唤醒包。

程序沿用 macOS 的 [Quartz 会话事件接口](https://developer.apple.com/documentation/coregraphics/cgeventtaplocation/cgsessioneventtap)。Windows 提示只表示 Mac 端 TwinFlow 已接受请求，系统登录框可能限制模拟输入。若指针或按键没有响应，请按 F12 返回，在 Mac 本机解锁。关机重启后的首次登录、FileVault 启动解锁和 Windows 安全桌面不在支持范围内。

### Mac 设置

Mac 菜单栏可开始或停止共享、切换双向剪贴板和本地增强。Windows 托盘右键也能暂停、恢复连接和切换剪贴板。Mac 设置窗口的侧栏显示连接状态，底部可检查更新。关掉窗口后，点菜单栏图标中的「TwinFlow 设置…」可重新打开。

- 「设备与屏幕」用于连接电脑、核对配对码、调整屏幕位置和管理共享选项。连接后，屏幕图显示已保存的排列，绿线标出可穿过的边缘。点「排列屏幕…」编辑，点「完成」才同步保存。
- 「鼠标」用于开关本地增强、调整跨屏指针速度和滚轮手感。
- 「按键与手势」用于设置跨系统修饰键、中键和两个侧键的操作。

### 本机网卡

两端均为 0.11.0 或更高版本时，窗口的网卡行和 Mac 菜单栏菜单显示连接的往返时间。Windows 托盘右键菜单在打开时显示当前值。测量包含排队时间，不代表鼠标到屏幕的总延迟。两端均为 0.16.0 或更高版本时，由一端每 750 毫秒发起测量，另一端随下一次请求获得上一次的读数，空闲心跳消息减半。

单条输入立即发送。积压时单次最多合并写入 32 条已排队的消息，不额外等待。收发队列只合并相邻的普通指针位置，按键、滚轮、拖动与穿屏保留顺序。跨屏后静止半秒且没有按住按键或鼠标按钮时，控制状态检查从每 50 毫秒一次改为每 250 毫秒一次，新输入仍由系统事件立即触发。

双向剪贴板已开启时，Mac 活跃期间每 200 毫秒检查一次剪贴板版本。检测到约 30 秒没有输入后，检查间隔放宽到 600 毫秒。穿屏、返回或收到远端复制和剪切快捷键时，约 15 毫秒后提前检查。仅在检测到内容变化时读取数据。Windows 优先响应系统通知。暂停穿屏不会关闭已启用的剪贴板。

在 Mac 菜单栏或 Windows 托盘右键菜单选择「连接网卡」。自动模式在发起连接时优先尝试同网段的有线接口。指定某张实体网卡后只用该网卡，拔掉后等待恢复。要允许其他网卡，请切回自动。连接后，窗口显示当前连接所用的本机网卡。两端各自保存「仅用实体网卡」，默认开启。开启时只使用系统识别的实体以太网和 Wi-Fi，排除 VPN、虚拟网卡和无法确认类型的接口。发现、配对、键鼠和剪贴板遵循同一设置。没有可用接口时等待重连。关闭可允许其他具备广播能力的局域网接口，仍限同一私人 IPv4 子网。切换时会重新连接，不改变系统路由或 GitHub 更新的联网方式。

### 显示器尺寸

- 多屏时，主屏标为 1。各自系统设置决定组内位置和缩放，镜像画面按一块屏幕处理。拔插显示器或更改排列后会重连。配对后两端通过加密连接交换桌面坐标、主屏尺寸和布局参数，不传送屏幕画面、显示器型号或序列号。
- 自动值不准确时，在 Mac「排列屏幕…」或 Windows「校准尺寸」中填写本机或对方主屏的对角线英寸数，例如 23.8 或 27。范围为 4 到 200 英寸，最多一位小数。校准时使用当前桌面宽高比。Mac 点「完成」，Windows 点「保存」，两端同步记住该配对的校准值。更换主屏后可清空对应输入框，或点「恢复自动」后保存。
- 两块主屏的尺寸都可用时，主屏的实际宽高决定各自整组的比例。副屏沿用系统桌面的相对大小和位置，不单独按英寸缩放。任何一端缺少尺寸时，两端都暂按桌面比例排列，补填后生效。

## 双向剪贴板

1. 首次键鼠连接后，点击任意一端的「双向剪贴板」，再从另一端开启确认。首次授权前不读取剪贴板。双方同意后，任一端可直接开关，不中断键鼠。重连会恢复上次的选择，如果记录不一致则暂停同步。取消配对会删除该设备的授权。
2. 两端显示正在同步后，复制新的纯文本、截图或普通文件。文件请在另一端的访达或文件资源管理器中粘贴。需要保留 Word、Excel 文档格式时请直接复制文件。仅选中内容复制时会优先同步纯文本。
3. 同步开启时，复制就会触发传输。密码或私密文件也可能被复制到对方。关闭不会撤回已发送的内容。旧设备配对记录不自动授予剪贴板权限。

Mac 菜单栏或 Windows 托盘右键菜单的「剪贴板传输」控制本机发送选项。每批文件上限可选 4、16 或 64 MiB（含文件名和封装），默认 16 MiB。达到 1 MiB 后在窗口内显示传输进度。文字与截图仍限 16 MiB。

两端都升级到 0.11.0 或更高版本后，可在发送端打开「允许发送文件夹」。默认关闭。开启后复制整个目录会连同子目录和隐藏文件一起发送，跳过 .DS_Store。请先检查有无私密内容。每批可选 1 至 32 项，含子目录最多 1024 项、32 层。保留空目录，不跟随符号链接，不传来源绝对路径。与旧版连接时只传普通文件，最多 16 MiB。文件名需能在两端使用且批次内不重名。任一文件不可传时跳过整批。文件只传名称与内容，不保留原权限及扩展属性。接收端先将新副本放在用户缓存目录 `TwinFlow/Clipboard` 内，再把这些文件放到系统剪贴板，原件保持不变。缓存最多 8 批，在剪贴板重连和接收新批次时清理超过 24 小时的缓存。已粘贴到目标目录的文件不受清理影响。

截图限制为 1600 万像素，Windows 侧为常见的 24 或 32 位 DIB，转换不保留透明度。剪贴板使用独立的 TLS 连接，连接中断后单独重试。程序不会把配对密钥、键盘输入或剪贴板内容写入日志。

## 键鼠与连接

- Windows 的 TwinFlow 窗口位于前台时，跨屏后通过 Raw Input 转发实体键盘按键，无需收起窗口。切换 Windows 前台窗口或按 F12 可返回本机。
- 两端均为 0.12.0 或更高版本时，首次连接会记住当前排列。接入扩展屏时沿用系统排列，保持两台电脑原主屏的相对位置。插拔后会短暂重连，回到已保存的屏幕组合会恢复对应排列。
- 若新屏与另一台电脑的屏幕重叠，或两组屏幕不再接壤，穿屏会暂停，连接和剪贴板仍可使用。请在 TwinFlow 拖动一组屏幕，直到出现绿线。也可以在系统显示设置中调整扩展屏位置。

- 只有接壤的边缘可以穿过，错开部分会挡住指针。斜向穿屏按轨迹与边缘的交点计算，保留越界余量。接鼠标的一端跟踪指针位置并直接处理返回，可立即反向穿屏。F12 仍会返回本机对应边缘的中部。
- 同系统键位保持原样。跨系统默认 Windows Ctrl 对应 Mac Command，Windows Win 对应 Mac Control。可以在 Mac「按键与手势」里关闭互换。系统保留快捷键和媒体键可能由本机处理。
- 字母、数字、退格和方向键按接收端设置重复。发送端约每 50 毫秒确认普通键的按住状态，接收端超过 150 毫秒未收到确认就暂停连发。松键、返回、停止共享或断开会清除连发状态。

开启本地增强时，每条本地离散滚轮事件按方向计一格，避免把系统滚动行数当成格数重复加速。若设备合并多个刻度为一条事件，快滚距离可能偏短。Mac 普通鼠标滚轮和 Windows 传入滚轮以相同的物理方向滚动。「反转滚动方向」同时作用于两者。连续滚动、触控板手势及惯性事件沿用系统设置。

Mac 上单独开启本地增强即可用滚轮平滑、惯性、反转、按键映射和按住拖动。首次需手动开启，此后记住选择。Mac 本地指针由系统控制。「指针速度」仅设置传入 Mac 的跨屏指针的固定倍率。「滚轮速度」沿用原来的单格距离。「滚动顺滑度」默认 60%，同时控制连续快滚的加速和松手后的滑行，设为 0% 则每格立即移动固定距离。反向拨动会立即取消原方向的惯性。Mac 端为本地临时签名，Windows 端未签名。无需 Karabiner、管理员辅助程序或开机服务。权限由用户在系统中授予。

- Windows 新窗口采用 Win32 自绘、系统字体及原生按钮与输入框。Win11 风格，跟随系统应用主题，支持浅色与深色。预览用相同绘图布局及 Mac 代绘文字。
- 仅在可信私人 IPv4 子网使用。UDP 49382 用于发现，未配对时接收方会响应设备名。配对后发现请求与响应包含随机数和 HMAC。TCP 49381 用于比较数字和后续的双向认证键鼠连接。
- 首次配对的临时 TLS 连接只用来核对设备，未预置信任。双方先交换随机数和名称的哈希承诺，再交换原文，将握手、随机数和设备名绑定到核对数字及新配对密钥。双方确认后另建 TLS 1.3 连接，采用双向控制协议和独立剪贴板通道。
- 配对记录含对端名称、地址、密钥、连接角色、屏幕方向、相对偏移、尺寸校准值和剪贴板选择。配对时负责监听的一端在本机保留最近 16 种屏幕组合的几何信息和排列，不保存屏幕序列号。Mac 写入当前用户的 ~/Library/Application Support/TwinFlow/pair-v3.dat，文件权限 0600。Windows 在 %APPDATA% 下的 TwinFlow 目录使用 [Windows DPAPI](https://learn.microsoft.com/en-us/windows/win32/api/dpapi/nf-dpapi-cryptprotectdata) 保护记录。取消配对会删除本机记录。

每台电脑最多 32 块扩展桌面显示器，桌面总宽高各不超过 65535，屏幕区域不能重叠。普通桌面支持双向控制。锁屏控制仅限单独授权后的 Windows 到 Mac 方向，实际输入取决于系统。暂不支持跨屏拖拽或控制高权限窗口。新版本四种组合均待真实双机验证。已验证构建、协议模拟、同意与撤销、文本和文件双向传输模拟、截图格式转换、Mac 独立测试剪贴板的文件地址与文字读写。Windows 文件资源管理器和 Mac 访达的实际跨机粘贴待验证。请先退出其他共享或鼠标增强工具。

## 源码目录

| 目录 | 用途 |
| --- | --- |
| [cmd/twinflow](cmd/twinflow) | 两端应用、配对、跨屏计算和系统输入。带 `flow` 标签构建免驱版，不带时构建备用 TwinHID。 |
| [internal/monitor](internal/monitor) | Mac 与 Windows 扩展桌面坐标、主屏识别和物理尺寸读取 |
| [internal/clipboard](internal/clipboard) | 剪贴板文件、截图格式和缓存处理 |
| [internal/updater](internal/updater) | 更新验签、校验和安装 |
| [cmd/twinrelease](cmd/twinrelease) | 制作签名更新包 |
| [macos](macos) | 双端构建、图标资源、滚轮算法及驱动辅助工具 |

## 构建与离线测试

在 Apple Silicon Mac 上使用 Go 1.26 或更高版本、Xcode 命令行工具和 Python 3。以下操作不启用键鼠控制。

```sh
sh macos/package-flow.sh
./dist/TwinFlow/TwinFlow.app/Contents/MacOS/TwinFlow --self-test
./dist/TwinFlow/TwinFlow.app/Contents/MacOS/TwinFlow --clipboard-test
go test -race -tags flow ./cmd/... ./internal/...
TWINFLOW_TEST_IDLE=120s go test -race -tags flow -count=1 -run '^TestIdleSession$' ./cmd/twinflow
TWINFLOW_TEST_SHARED_IDLE=2m go test -tags flow -count=1 -run '^TestSharedIdleSession$' -v ./cmd/twinflow
go vet -tags flow ./cmd/... ./internal/...
GOOS=windows GOARCH=amd64 go vet -tags flow ./cmd/... ./internal/...
clang -std=c11 -Wall -Werror macos/test_motion.c -o /tmp/twinflow-test && /tmp/twinflow-test
./dist/TwinFlow/TwinFlow.app/Contents/MacOS/TwinFlow --preview > /tmp/twinflow-preview.png
./dist/TwinFlow/TwinFlow.app/Contents/MacOS/TwinFlow --preview --layout-view > /tmp/twinflow-layout.png
```

单独测量指针处理、加密传输、窗口绘制和剪贴板转换，可运行以下基准。输入使用模拟数据，文件放在测试临时目录。拖动测试预先排入 32 条消息，单条移动测试不预排。结果仅反映对应代码的开销，真实延迟和功耗还受系统调度、显示器和网络影响。

```sh
go test -tags flow -run '^$' -bench 'Benchmark(Pointer|ControlTLS|Panel|Screenshot|PackFolder)$' -benchmem -count=5 ./cmd/twinflow ./internal/clipboard
```

Mac 的 `--preview` 可加 `--linked-view`、`--groups-view`、`--pair-view`、`--mouse-view`、`--keys-view` 或 `--layout-view`，加 `--dark` 可检查深色外观，`--menu-test` 检查菜单和子菜单。在 `--linked-view` 下加 `--paused-view` 或 `--peer-paused-view` 可检查本机或对方暂停穿屏时的提示，`--wake-view` 和 `--locked-view` 分别模拟亮屏授权和对方锁屏，`--lock-input-view` 模拟锁屏控制授权，`--game-view` 模拟全屏游戏期间的提示。预览使用示例设备，检查侧栏切换和控件点击区域，将 PNG 写入标准输出。预览不会启动共享或更改设置。

如需离线检查 Windows 布局，在 Mac 运行以下命令。输出使用示例设备，不访问真实键鼠。

```sh
out=$(mktemp -d)
TWINFLOW_PREVIEW_DIR="$out" go test -tags flow -run '^TestPanel$' -count=1 ./cmd/twinflow
swift macos/panel-preview.swift "$out/nearby" "$out/dark" "$out/groups" "$out/size" "$out/pair"
echo "$out"
```

不带 flow 标签时构建原 TwinHID 驱动版。两个版本使用同一键鼠端口，一次只运行一个接收端。

---

# TwinHID

Windows 11 x64 发送，Apple Silicon Mac 接收。当前为命令行原型。仅在自己信任的局域网和设备上使用。

**当前状态**　Mac 默认使用 [Karabiner 独立虚拟 HID 驱动](https://github.com/pqrs-org/Karabiner-DriverKit-VirtualHIDDevice)，目前只做离线测试。没有安装驱动、激活扩展或执行提权。双机输入、实际滚动手感、Mac Mouse Fix 兼容和退出清理尚待实测。

## 离线测试

将 dist/TwinHID-driver/TwinHID 和 dist/TwinHID-driver/TwinHID-Bridge 保持在同一目录。以下测试不需要安装驱动或管理员权限。

```sh
./dist/TwinHID-driver/TwinHID --self-test
go test -race ./cmd/... ./internal/...
```

适配目标为官方 9.0.0 安装包、驱动 1.8.0、客户端协议 7。构建时将该版本的完整上游源码目录作为参数传给 `sh macos/build-bridge.sh /path/to/Karabiner-DriverKit-VirtualHIDDevice`。桥接程序使用官方 C++ 客户端，按需拆分超出 ±127 的位移，保留总位移，滚轮增量只发送一次。

## 待获准安装后再验证

独立驱动需要 macOS 的系统扩展批准。安装状态独立于进程。运行接收端时请始终使用普通用户。默认程序先检查驱动服务文件，缺失时立即退出。安装后 `./dist/TwinHID-driver/TwinHID --probe` 将请求管理员授权运行本地 TwinHID-Bridge，等待虚拟键盘和鼠标都就绪再退出。请仅使用自己编译并核实来源、路径和写入权限的辅助程序。不要将联网主程序以 root 启动。桥接程序使用标准输入管道，不接收网络连接。它尝试在会话结束时停止自己启动的守护进程，不停止其他应用的服务。未注册开机启动项。正式部署前需要验证权限隔离、程序完整性、异常退出与驱动清理。

## 验证连接

1. 在 Mac 项目目录运行 `./dist/TwinHID-driver/TwinHID --check-link`，输入 Windows 在同一私人局域网的 IPv4。Mac 仅接受指定来源，使用 TCP 49381。
2. 将 dist/TwinHID-driver/TwinHID.exe 复制到 Windows 并运行。输入接收端显示的 IP 和本次 32 位十六进制密钥。两端都显示 TLS OK 表示验证通过。该模式不采集、发送或注入键鼠输入。
3. 密钥在控制台可见，仅供两端使用，不要截屏分享。接收端每次重启重新生成密钥。关闭程序即停止，未安装后台服务。

## 备选的 Apple 直接授权路线（当前不使用）

1. 运行 `./dist/TwinHID-driver/TwinHID --apple-hid --probe` 检查当前进程权限。macOS 要求接收端签名包含 [com.apple.developer.hid.virtual.device](https://developer.apple.com/documentation/bundleresources/entitlements/com.apple.developer.hid.virtual.device)。辅助功能、输入监控和普通临时签名无法提供这项授权。检查失败不会创建虚拟设备或开始监听。
2. 按 [申请说明和英文草稿](macos/申请说明.md) 核实开发者账号权限、申请并启用 HID Virtual Device，准备本机的开发签名身份和匹配的 macOS 开发描述文件。独立命令行程序缺少嵌入描述文件的位置，因此使用 [Apple 的应用包结构](https://developer.apple.com/documentation/xcode/signing-a-daemon-with-a-restricted-entitlement)。TwinHID 仍手动从终端启动。
3. 在项目根目录执行以下命令。把描述文件路径和 Bundle ID 换为实际值。工具只签署本地开发包，不注册 App ID、不向 Apple 提交申请，不覆盖已有 .app。

```sh
PROFILE="$HOME/Downloads/TwinHID.provisionprofile"
BUNDLE_ID=app.twinhid.receiver
python3 macos/sign.py "$PROFILE" --bundle-id "$BUNDLE_ID"
python3 macos/sign.py "$PROFILE" --bundle-id "$BUNDLE_ID" --sign
./dist/TwinHID-driver/TwinHID.app/Contents/MacOS/TwinHID --apple-hid --probe
```

只有签名包中的程序输出 `HID OK`，才说明两种设备均已成功创建。探测后立即释放，无键鼠输入。签名工具检查描述文件中的配置，最终授权由 macOS 判断。需要注意开发包含本机描述文件，请勿公开分发。普通 `dist/TwinHID-driver/TwinHID` 保持独立，签名后不会自动变成授权版本。

## 双机测试

设备可用后才进行以下双机测试。Mac 运行 `./dist/TwinHID-driver/TwinHID`，按连接验证流程配对。两端各一块主屏，Mac 在左。松开所有按键后，从 Windows 向左越界。Mac 从右边缘继续右移返回。Windows 端预留 F12 强制返回，失焦或断线时恢复本地控制。跨屏定位按相对高度换算，日常移动交由目标系统处理。

键盘按物理键位传递，Windows 键对应 GUI（Mac Command），Ctrl 保留 Control。支持常见 PC 键、修饰键及最多六个普通键同时按下。暂不覆盖媒体键、特殊系统组合键、锁屏、安全桌面和跨设备拖拽。系统快捷键可能被 Windows 截获。鼠标支持相对移动、五键和横纵滚轮。请先用空白文档验证是否存在本地重复输入、按键残留或焦点问题。

## 构建与扩展

在 Apple Silicon Mac 上用 Go 1.26+ 和 Xcode 命令行工具构建，无第三方 Go 依赖。

```sh
mkdir -p dist/TwinHID-driver
go test ./cmd/... ./internal/...
python3 -B -m unittest discover -s macos
go build -ldflags="-s -w" -o dist/TwinHID-driver/TwinHID ./cmd/twinflow
GOOS=windows GOARCH=amd64 go build -ldflags="-s -w" -o dist/TwinHID-driver/TwinHID.exe ./cmd/twinflow
```

- cmd/twinflow 下的 pair.go 与 link.go 负责两端配对、TLS 1.3、固定长度消息和接收状态机。TLS 身份由随机会话密钥按角色分别派生，双方校验证书。
- main_windows.go 负责 Windows Raw Input、焦点和切换。input.go 将扫描码和鼠标状态编码为 HID 报告。
- hid_darwin.go 使用 Security 的 SecTask 接口检查权限，通过 SDK 的 IOKit/hidsystem/IOHIDUserDevice.h 创建设备并提交带时间戳的输入报告。
- 反向控制可复用配对和报告格式。需要另写 Mac 采集模块、Windows 接收模块和反向边缘策略。若用 [Windows VHF](https://learn.microsoft.com/en-us/windows-hardware/drivers/hid/virtual-hid-framework--vhf-)，还需单独构建、签名、部署 HID 源驱动。
