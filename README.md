# TwinFlow 0.6.0 免驱测试版

[使用说明](macos/TwinFlow-测试说明.txt) · [构建与离线测试](#构建与离线测试)

## 获取和更新

从 [GitHub Releases](https://github.com/zhenli1596-arch/TwinFlow/releases/latest) 获取新版。Mac 使用 mac.zip 中的 TwinFlow.app，Windows 解压 TwinFlow-Windows.zip 后运行 TwinFlow.exe。请放在当前用户可写的位置。Mac 使用本地临时签名，Windows 程序未签名。

- 旧版首次升级时，先从 Mac 菜单栏和 Windows 托盘退出旧版，再分别打开 0.6.0。配对与剪贴板设置保留。
- 打开应用后约 8 秒自动查询 GitHub，也可从 Mac 菜单栏或 Windows 托盘右键菜单点「检查更新」。无需 GitHub 账号。连接 GitHub 会产生通常的网络请求，包括来源 IP 和客户端版本。键鼠、剪贴板、设备名与配对记录不随请求发送。离线仍可使用局域网功能。
- 仅在确认后下载当前平台的新版。程序先验证 Ed25519 签名和 SHA-256 摘要，再在原位置安装。安装后从原位置重新打开应用。只读目录、系统权限或文件占用可能阻止替换，此时可手动更新。
- 本地执行 `sh macos/package-flow.sh` 固定生成 `dist/TwinFlow/TwinFlow.app`、`TwinFlow-Windows.zip` 和使用说明。版本记录见 Git。自行构建的副本默认也查询本项目的发布页。

## Windows 托盘与跨屏

- 最小化或点「×」收至系统托盘。单击图标恢复窗口，右键可断开并暂停重连、恢复自动连接或退出 TwinFlow。退出后停止连接和剪贴板同步。无开机启动项。
- 连接后可继续使用其他 Windows 窗口。松开按键和鼠标按钮，向左移出主屏即可进入 Mac，无需先激活设置窗口。跨屏期间 Windows 左侧显示控制提示，F12 可立即返回。
- 本机操作时只用 Raw Input 检测鼠标越界。仅在已配对、已连接并主动越界后，才临时转发按键、点击和滚轮。返回、Windows 前台窗口变更或断线时释放控制。锁屏和休眠会断开连接，恢复后按原设置重连。
- 已通过两分钟空闲后的加密通信与模拟输入测试。Windows 11 托盘操作、焦点切换和休眠恢复仍待真机验证。

## 双向剪贴板

1. 首次键鼠连接后，点击任意一端的「双向剪贴板」，再从另一端开启确认。首次授权前不读取剪贴板。双方同意后，任一端可直接开关，不中断键鼠。重连会恢复上次的选择，如果记录不一致则暂停同步。取消配对会删除该设备的授权。
2. 两端显示正在同步后，复制新的纯文本、截图或普通文件。文件请在另一端的访达或文件资源管理器中粘贴。需要保留 Word、Excel 文档格式时请直接复制文件。仅选中内容复制时会优先同步纯文本。
3. 同步开启时，复制就会触发传输。密码或私密文件也可能被复制到对方。关闭不会撤回已发送的内容。两端均需使用 0.5 或更新版，旧设备配对记录不自动授予剪贴板权限。

每次最多 16 MiB（含文件名和封装）。单批 1 至 32 个普通文件，不递归传文件夹，不跟随符号链接，不传源目录。文件名需能在两端使用且批次内不重名。任一文件不可传时跳过整批。文件只传名称与内容，不保留原权限及扩展属性。接收端先将新副本放在用户缓存目录 `TwinFlow/Clipboard` 内，再把这些文件放到系统剪贴板，原件保持不变。缓存最多 8 批，在剪贴板重连和接收新批次时清理超过 24 小时的缓存。已粘贴到目标目录的文件不受清理影响。

截图限制为 1600 万像素，Windows 侧为常见的 24 或 32 位 DIB，转换不保留透明度。剪贴板使用独立的 TLS 连接，连接中断后单独重试。程序不会把配对密钥、键盘输入或剪贴板内容写入日志。

## 键鼠与连接

- 从 Mac 右边缘返回时，按移动轨迹与边缘交点的相对高度定位。Windows 在离开时的高度隐藏指针，返回时重新读取屏幕高度并在显示前核对位置。F12 仍会紧急返回 Windows 左侧中部。
- 操作 Mac 时默认左右 Ctrl 对应 Command、左右 Win 对应 Control，Ctrl+C/V 可复制粘贴。可在 Mac「按键与手势」里取消「跨屏时互换 Ctrl 与 Win」，设置自动保存。已按住的组合键沿用原映射直到松开修饰键。两端本地键盘布局不变。
- 长按字母、数字、退格、方向键等按 Mac 系统设置重复，Command 组合键不连发。Windows 有普通键按下时每 50 毫秒确认一次状态，Mac 超过 150 毫秒没收到按键确认就暂停连发。松键、返回、停止接收或断开连接会清除连发状态。

开启本地增强时，每条本地离散滚轮事件按方向计一格，避免把系统滚动行数当成格数重复加速。若设备合并多个刻度为一条事件，快滚距离可能偏短。Mac 普通鼠标滚轮和 Windows 传入滚轮以相同的物理方向滚动。「反转滚动方向」同时作用于两者。连续滚动、触控板手势及惯性事件沿用系统设置。

Mac 上单独开启本地增强即可用滚轮平滑、惯性、反转、按键映射和按住拖动。首次需手动开启，此后记住选择。Mac 本地指针由系统控制。「指针速度」仅设置 Windows 跨屏指针的固定倍率。「滚轮速度」沿用原来的单格距离。「滚动顺滑度」默认 60%，同时控制连续快滚的加速和松手后的滑行，设为 0% 则每格立即移动固定距离。反向拨动会立即取消原方向的惯性。Mac 端为本地临时签名，Windows 端未签名。无需 Karabiner、管理员辅助程序或开机服务。权限由用户在系统中授予。

初次使用时先在 Mac 点击「开始接收」，在 Windows 的「附近的 Mac」中选择设备并点「配对」。只在确认两端 8 位数字一致后分别点击「数字一致」。下次打开两端会自动重连，手动断开可以暂停。未发现设备时可在 Windows 一侧手动输入 Mac 局域网 IPv4。配对后只认保存的设备，更换设备需在两台电脑上分别取消配对。

- Windows 新窗口采用 Win32 自绘、系统字体及原生按钮与输入框。Win11 风格，跟随系统应用主题，支持浅色与深色。预览用相同绘图布局及 Mac 代绘文字。
- 仅在可信私人 IPv4 子网使用。UDP 49382 用于发现，未配对时接收方会响应设备名。配对后发现请求与响应包含随机数和 HMAC。TCP 49381 用于比较数字和后续的双向认证键鼠连接。
- 首次配对的临时 TLS 连接只用来核对设备，未预置信任。双方先交换随机数和名称的哈希承诺，再交换原文，将握手、随机数和设备名绑定到核对数字及新配对密钥。双方确认后另建 TLS 1.3 连接，原有键鼠输入协议和独立剪贴板通道继续使用。
- 配对记录含对端名称、地址、密钥和剪贴板选择。Mac 写入当前用户的 ~/Library/Application Support/TwinFlow/pair-v3.dat，文件权限 0600。Windows 在 %APPDATA% 下的 TwinFlow 目录使用 [Windows DPAPI](https://learn.microsoft.com/en-us/windows/win32/api/dpapi/nf-dpapi-cryptprotectdata) 保护记录。取消配对会删除本机记录。

主屏单屏原型，不支持锁屏、安全桌面、跨屏拖拽。已验证构建、两端协议回环、同意与撤销、文本和文件双向传输模拟、截图格式转换、Mac 独立测试剪贴板的文件地址与文字读写。Windows 文件资源管理器和 Mac 访达的实际跨机粘贴待验证。请先退出其他共享或鼠标增强工具。

## 构建与离线测试

在 Apple Silicon Mac 上使用 Go 1.26 或更高版本、Xcode 命令行工具和 Python 3。以下操作不启用键鼠控制。

```sh
sh macos/package-flow.sh
./dist/TwinFlow/TwinFlow.app/Contents/MacOS/TwinFlow --self-test
./dist/TwinFlow/TwinFlow.app/Contents/MacOS/TwinFlow --clipboard-test
go test -race -tags flow ./...
TWINFLOW_TEST_IDLE=120s go test -race -tags flow -count=1 -run '^TestIdleSession$' .
go vet -tags flow ./...
GOOS=windows GOARCH=amd64 go vet -tags flow ./...
clang -std=c11 -Wall -Werror macos/test_motion.c -o /tmp/twinflow-test && /tmp/twinflow-test
./dist/TwinFlow/TwinFlow.app/Contents/MacOS/TwinFlow --preview > /tmp/twinflow-preview.png
```

如需离线检查 Windows 布局，在 Mac 运行以下命令。输出使用示例设备，不访问真实键鼠。

```sh
out=$(mktemp -d)
TWINFLOW_PREVIEW_DIR="$out" go test -tags flow -run '^TestPanel$' -count=1
swift macos/panel-preview.swift "$out/nearby" "$out/dark" "$out/pair"
echo "$out"
```

不带 flow 标签时构建原 TwinHID 驱动版。两个版本使用同一键鼠端口，一次只运行一个接收端。

---

# TwinHID

Windows 11 x64 发送，Apple Silicon Mac 接收。当前为命令行原型。仅在自己信任的局域网和设备上使用。

**当前状态**　Mac 默认使用 [Karabiner 独立虚拟 HID 驱动](https://github.com/pqrs-org/Karabiner-DriverKit-VirtualHIDDevice)，目前只做离线测试。没有安装驱动、激活扩展或执行提权。双机输入、实际滚动手感、Mac Mouse Fix 兼容和退出清理尚待实测。

## 离线测试

将 dist/TwinHID 和 dist/TwinHID-Bridge 保持在同一目录。以下测试不需要安装驱动或管理员权限。

```sh
./dist/TwinHID --self-test
go test -race ./...
```

适配目标为官方 9.0.0 安装包、驱动 1.8.0、客户端协议 7。构建时将该版本的完整上游源码目录作为参数传给 `sh macos/build-bridge.sh /path/to/Karabiner-DriverKit-VirtualHIDDevice`。桥接程序使用官方 C++ 客户端，按需拆分超出 ±127 的位移，保留总位移，滚轮增量只发送一次。

## 待获准安装后再验证

独立驱动需要 macOS 的系统扩展批准。安装状态独立于进程。运行接收端时请始终使用普通用户。默认程序先检查驱动服务文件，缺失时立即退出。安装后 `./dist/TwinHID --probe` 将请求管理员授权运行本地 TwinHID-Bridge，等待虚拟键盘和鼠标都就绪再退出。请仅使用自己编译并核实来源、路径和写入权限的辅助程序。不要将联网主程序以 root 启动。桥接程序使用标准输入管道，不接收网络连接。它尝试在会话结束时停止自己启动的守护进程，不停止其他应用的服务。未注册开机启动项。正式部署前需要验证权限隔离、程序完整性、异常退出与驱动清理。

## 验证连接

1. 在 Mac 项目目录运行 `./dist/TwinHID --check-link`，输入 Windows 在同一私人局域网的 IPv4。Mac 仅接受指定来源，使用 TCP 49381。
2. 将 dist/TwinHID.exe 复制到 Windows 并运行。输入接收端显示的 IP 和本次 32 位十六进制密钥。两端都显示 TLS OK 表示验证通过。该模式不采集、发送或注入键鼠输入。
3. 密钥在控制台可见，仅供两端使用，不要截屏分享。接收端每次重启重新生成密钥。关闭程序即停止，未安装后台服务。

## 备选的 Apple 直接授权路线（当前不使用）

1. 运行 `./dist/TwinHID --apple-hid --probe` 检查当前进程权限。macOS 要求接收端签名包含 [com.apple.developer.hid.virtual.device](https://developer.apple.com/documentation/bundleresources/entitlements/com.apple.developer.hid.virtual.device)。辅助功能、输入监控和普通临时签名无法提供这项授权。检查失败不会创建虚拟设备或开始监听。
2. 按 [申请说明和英文草稿](macos/申请说明.md) 核实开发者账号权限、申请并启用 HID Virtual Device，准备本机的开发签名身份和匹配的 macOS 开发描述文件。独立命令行程序缺少嵌入描述文件的位置，因此使用 [Apple 的应用包结构](https://developer.apple.com/documentation/xcode/signing-a-daemon-with-a-restricted-entitlement)。TwinHID 仍手动从终端启动。
3. 在项目根目录执行以下命令。把描述文件路径和 Bundle ID 换为实际值。工具只签署本地开发包，不注册 App ID、不向 Apple 提交申请，不覆盖已有 .app。

```sh
PROFILE="$HOME/Downloads/TwinHID.provisionprofile"
BUNDLE_ID=app.twinhid.receiver
python3 macos/sign.py "$PROFILE" --bundle-id "$BUNDLE_ID"
python3 macos/sign.py "$PROFILE" --bundle-id "$BUNDLE_ID" --sign
./dist/TwinHID.app/Contents/MacOS/TwinHID --apple-hid --probe
```

只有签名包中的程序输出 `HID OK`，才说明两种设备均已成功创建。探测后立即释放，无键鼠输入。签名工具检查描述文件中的配置，最终授权由 macOS 判断。需要注意开发包含本机描述文件，请勿公开分发。普通 `dist/TwinHID` 保持独立，签名后不会自动变成授权版本。

## 双机测试

设备可用后才进行以下双机测试。Mac 运行 `./dist/TwinHID`，按连接验证流程配对。两端各一块主屏，Mac 在左。松开所有按键后，从 Windows 向左越界。Mac 从右边缘继续右移返回。Windows 端预留 F12 强制返回，失焦或断线时恢复本地控制。跨屏定位按相对高度换算，日常移动交由目标系统处理。

键盘按物理键位传递，Windows 键对应 GUI（Mac Command），Ctrl 保留 Control。支持常见 PC 键、修饰键及最多六个普通键同时按下。暂不覆盖媒体键、特殊系统组合键、锁屏、安全桌面和跨设备拖拽。系统快捷键可能被 Windows 截获。鼠标支持相对移动、五键和横纵滚轮。请先用空白文档验证是否存在本地重复输入、按键残留或焦点问题。

## 构建与扩展

在 Apple Silicon Mac 上用 Go 1.26+ 和 Xcode 命令行工具构建，无第三方 Go 依赖。

```sh
mkdir -p dist
go test ./...
python3 -B -m unittest discover -s macos
go build -ldflags="-s -w" -o dist/TwinHID .
GOOS=windows GOARCH=amd64 go build -ldflags="-s -w" -o dist/TwinHID.exe .
```

- pair.go 与 link.go 负责两端配对、TLS 1.3、固定长度消息和接收状态机。TLS 身份由随机会话密钥按角色分别派生，双方校验证书。
- main_windows.go 负责 Windows Raw Input、焦点和切换。input.go 将扫描码和鼠标状态编码为 HID 报告。
- hid_darwin.go 使用 Security 的 SecTask 接口检查权限，通过 SDK 的 IOKit/hidsystem/IOHIDUserDevice.h 创建设备并提交带时间戳的输入报告。
- 反向控制可复用配对和报告格式。需要另写 Mac 采集模块、Windows 接收模块和反向边缘策略。若用 [Windows VHF](https://learn.microsoft.com/en-us/windows-hardware/drivers/hid/virtual-hid-framework--vhf-)，还需单独构建、签名、部署 HID 源驱动。
