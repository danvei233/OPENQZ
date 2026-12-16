# RemoteWebPlus V8（原包说明，仅供存档）

Vue 3、TypeScript、Vite、Tailwind CSS 和 shadcn-vue。启动时显示首次连接动画，随后进入本地模拟的 Windows 资源管理器。示例地址只作界面标识，页面不会向该地址发起连接，不收集凭据，也不会操作真实文件。

## 本地运行

使用 Node.js 22.13+ 或 24。解压后执行以下命令。

```sh
npm ci
npm run dev
```

执行 `npm test` 运行手势、显示、连接和终端测试（SSH 用临时回环服务和临时密钥）。执行 `npm run build` 进行类型检查，并把界面脚本、图片、CSS 和依赖内联到 `dist/index.html`。部署整个 `dist/` 以包含应用清单和桌面图标。在手机上建议通过 HTTPS 打开，确保浏览器支持系统剪贴板和输入法。

## 设备与操作

用 `?view=devices` 直接打开 Devices。点「编辑」修改连接偏好，点 Info 查看关于我们和操作说明。电脑首次打开默认直接操作，使用系统鼠标。已保存的设备保留原来的操作方式。
在文件列表的空白处按住鼠标拖动框选，Ctrl 切换选中，Shift 追加。两种触屏模式都支持快速点两下，第二下按住再向任意方向拖动。在空白处起拖可框选，从文件图标或名称起拖则拖动文件。悬浮鼠标模式先把指针移到起拖点。123 与 ABC 切换时，数字和功能键保持固定行高，整块移入或移出。

## Windows 显示和音频

- 手机端铺满可用视口。连接加载页即可轻触进入全屏，取消按钮和键盘操作除外。手动退出后不自动重进。若在切换应用期间丢失全屏，返回后短暂显示全屏键，下一次符合条件的触控会尝试恢复。安卓浏览器支持安装时，可将网站安装到主屏幕，从图标启动时由应用清单请求全屏，浏览器可能回退到独立窗口。Windows 顶栏常驻放大镜、Windows 标志和键盘。右下角全屏键在进入会话时显示 5 秒，淡出后不拦截操作。轻点顶栏的图标间隙，或把鼠标移到右下角可再次唤出。点全屏键后图标随实际状态变化，1.6 秒后淡出。SSH 也使用同一临时按钮，轻点标签栏空白处可重新唤出，标签菜单中也有全屏入口。部分内嵌浏览器可能拒绝全屏。
- 全屏和普通窗口使用 `viewport-fit=contain` 与 `interactive-widget=resizes-content`。浏览器缩小容器时辅助栏由 CSS 贴底。键盘覆盖页面时优先读取键盘顶部坐标，再回退至 visualViewport 可见下沿。试验链接 `?imeMode=system` 在请求全屏时建议保留系统导航界面，浏览器可能忽略。另一个对照 `?imeMode=overlay&imeDebug=1` 在顶层移动全屏尝试覆盖模式，1.5 秒未检测到键盘时恢复原生缩放，保留回退前的视口和键盘读数直到离开全屏或会话。
- 两种会话共用布局。全屏由浏览器避开摄像头，控件只使用浏览器报告的剩余安全区。触屏设备进入全屏时，自动分辨率按全屏可用尺寸适配一次。固定分辨率保持原值。悬浮输入法不按全宽键盘占位。远程画布保留原有缩放和分辨率，键盘开关期间由本地容器裁剪。
- 在 Devices → 编辑 → Display 设置 Dynamic resolution，默认关闭。关闭时锁定连接时的远端尺寸，浏览器窗口变化只改变本地适配。开启时按窗口的 CSS 像素乘设备像素比更新宽高，单边限制为 320–8192 像素，合并 150 毫秒内的连续变化。两种模式均保留 Scaling。设备实际横竖屏切换会交换宽高，普通浏览器窗口改变长宽比不会触发旋转。Windows 软键盘弹出期间不请求新的远端分辨率。
- Connect audio 默认开启，可点 Test sound 试听本机声音。Windows 演示没有真实 RDP 音源。集成时，监听 display 事件中的 audio，并通过 `window.dispatchEvent(new CustomEvent('remote-audio', {detail: {deviceId, stream}}))` 传入 MediaStream，传 null 清除。仅在当前会话可见且开启音频时播放，不请求麦克风。

## 会话内修改设置

轻点 Windows 标志，或在 SSH 当前标签菜单点 Sessions。每张会话卡片上都有蓝色「编辑」按钮，右上角的 × 断开连接。点 SAVE 返回会话列表，取消则放弃草稿。Windows 的显示、音频、操作方式和剪贴板设置，以及 SSH 的字号和剪贴板设置分别按设备保存在当前站点的 localStorage 中。地址修改用于下次连接。清除网站数据或结束隐私浏览会移除本地配置。

## Linux SSH

轻点顶部 Windows 标志 → 主页 → Linux SSH，也可通过 `?view=ssh` 直接进入静态演示。普通部署下使用 xterm.js 与本地模拟命令，输入 `help` 查看命令。点顶部 + 新建独立标签，点当前标签可返回设备列表、切换会话、全屏、调整字号或关闭。右下角打开键盘，再点 … 切换扩展键，方向键可调历史记录。文件夹与常用命令按钮只插入文本，按回车执行。Ctrl、Alt 点一次作用于下一个按键。

- 左右滑动快捷栏中间的按键区。Tab 在 Ctrl 右侧，可试着输入 `cat R` 后按 Tab。继续向左滑可找到方向键、Home、End、翻页键和符号。桌面端支持拖动或滚轮。
- 轻点终端调出或重新聚焦输入法，单指上下滑动查看历史输出。双指捏合或按住 Ctrl 滚动滚轮调整字体（8–26 px），所有标签共享字号并自动保存。选择文本时先退出选择模式，再缩放。
- 输入法打开时切换标签或新建标签会保留输入焦点。系统键盘收起后，快捷栏恢复键盘入口。电脑上快捷栏常驻，点右侧 … 展开功能键。终端字号按设备保存，同一设备的标签共享字号。

### 本机 SSH 网关

此模式会操作你配置的真实服务器。单用户使用，浏览器与 Node 服务在同一设备上，所有标签均连接同一配置的 SSH 主机。静态演示站不包含这个服务。先执行 `npm ci` 和 `npm run build`，再在 Bash 中用自己的配置启动。

```sh
export SSH_HOST=linux.example.com
export SSH_PORT=22
export SSH_USER=demo
export SSH_KEY="$HOME/.ssh/id_ed25519"
export SSH_HOST_KEY='SHA256:替换为从可信渠道确认的服务端主机公钥指纹'
npm run ssh:local
```

打开命令行输出的随机本地地址，点击 Linux SSH。网关通过 ssh2 申请 PTY，使用 WebSocket 传输字节及窗口尺寸。当前支持 Node 进程直接读取的无口令私钥，密钥文件放在工程目录之外。浏览器不接收私钥。SSH_HOST_KEY 是服务端的主机公钥指纹，需与服务端实际协商的主机密钥对应。断开后按回车可重连。

网关只监听 127.0.0.1，启动地址持有访问权限，请勿分享、反代或暴露到公网。关闭会话会结束对应的 SSH 连接，按 Ctrl+C 停止本地服务。服务不包含多用户鉴权或跨设备访问功能。

## Windows 操作

- 轻点顶部 Windows 标志打开会话切换，按住它向左或向右拖动整条控制栏。从任一按钮上滑可收成一条横线，点横线或下滑展开。松手后位置会保留到本次会话结束。点手指或鼠标图标切换操作模式。点主页图标进入 Devices，保留当前会话。
- 放大镜切换 2 倍和原始视图。两种模式均可双指捏合缩放。悬浮鼠标模式以指针为放大中心，直接触控模式从左上角放大。
- 直接触控模式隐藏指针，单指点按、长按分别对应左键和右键。在文件列表内单指左滑可查看右侧列，上滑可查看后面的文件。可拖动滚动条或未最大化窗口的标题栏。放大或打开键盘时会出现四向圆钮，拖动它平移视野，双击后按住第二次拖动可重新定位圆钮。
- 直接触控的蓝色点击圈默认关闭。点顶部 Windows 标志 → 主页 → Devices → 设备的 … → Edit → Input → Show touch indicator，打开后点 SAVE。设置按设备保存，旧版本配置默认关闭。放大时的四向平移按钮不受影响。
- 悬浮鼠标模式中，单指向任意方向滑动只移动指针。抬手保留位置。单指点按触发左键，双指轻点或单指长按触发右键。单指或双指双击后按住并移动分别对应左右键拖动。将指针指向文件列表，双指平行滑动可滚动列表，双指改变间距缩放画面。放大后指针移到边缘时视野会跟随。
- 演示目录含 98 项，横向有溢出的列时才能左右滚动。微软的 Android 手势表明确说明了上下滚轮。本演示另支持双指横向滚动，文件列表使用两个方向独立的滚动条。
- 桌面浏览器的实体鼠标使用绝对坐标，滚轮滚动，Shift 加滚轮横向滚动，Ctrl 加滚轮缩放，中键拖动平移。
- 点顶部键盘。手机使用系统输入法。按系统的收起键时快捷键条也会收起，网页不会弹出替代字母键盘。电脑上点键盘图标只切换底部辅助栏，实体键盘仍可输入。快捷键条向左滑到最右侧，点 123 进入扩展区，点 ABC 返回。手机上切换时沿用同一条辅助栏，保留横向位置。点击时同步请求系统键盘收放，按键盘遮挡变化单向移动辅助栏，功能键区随剩余高度展开或收起。浏览器仅提供最终尺寸时用约 210 毫秒过渡，开启减少动态效果时直接切换。扩展区的 Number Keys / Special Keys 只切换右侧数字区和导航区。
- 点一次 Ctrl、Alt 或 Shift 再点其他键可组合输入，双击修饰键锁定，再点一次解锁。可尝试 Ctrl+A、Ctrl+F、F2、上下键和 Esc。
- 在 Devices 点齿轮或设备的 … → Edit。Clipboard 控制模拟会话的复制、粘贴能否使用浏览器系统剪贴板。关闭后只使用会话内缓存。开启后仍受浏览器授权和安全上下文限制，仅在执行复制或粘贴操作时访问纯文本。
- Customize display resolution 支持自动、预设、自定义宽高和缩放比例。选好后点 DONE、SAVE。设备配置保存在当前浏览器的 localStorage。
- 点会话缩略图的 × 可断开，重进设备可查看连接过渡。Offline PC 展示模拟的 0x204 错误。新增设备亦为本地演示。

- 首次连接时点底部 × 或按 Esc 可以取消。已连接设备的 … → Reconnect 可演示断线重连，显示本次重连的 Activity ID 和递增次数。在线时演示两次后回到原会话。桌面收到浏览器离线事件也会进入重连，恢复联网后继续。重连中点 × 或按 Esc 会断开这台设备并返回 Devices。次数和 ID 均由本地演示生成。

## 手势回归测试

试用版不读取导航栏参数或校准缓存。可选的 `?imeDebug=1` 显示当前视口、键盘上沿与辅助栏位置。

### 合入已有的 Vue 远程会话

接入时请同时检查 index.html 的视口声明、App.vue、样式、Keyboard.vue、TerminalSession.vue 和 lib 下的 session.ts、keyboardDock.ts 与 keyboardSwap.ts。保留你已有的远端输入与显示流。项目独立部署仅用于交互测试。

- 若宿主改了类名，请把样式末尾的全屏规则对应到真实容器。根容器需要有确定的高度，原示例使用 html、body、#app 高度 100%，会话从窗口顶部开始；不要在会话父级再次扣除键盘高度。沿用 `index.html` 的 viewport-fit=cover 和 `src/App.vue` 的全屏视口策略。保留 `--edge-top` 安全区变量。使用 iframe 时组件不改动顶层输入法策略，外层需要正确传递可用高度。
- 在测试站用 HTTPS 分别测试首开和刷新，反复切换 123、ABC，收起输入法，切换横竖屏、悬浮键盘和外接键盘。全屏恢复时检查最后一行能否点按。浏览器未返回几何信息且窗口完全不变时，无法区分未上报的停靠键盘与外接键盘，默认保留底部位置。网页无法绘制系统导航栏或浏览器窗口以外的区域。
- `npm test` 中的 keyboardComponent 测试使用 Vue 自定义渲染器和模拟几何事件，覆盖 Win 与 SSH 共用的键盘组件，不包含安卓系统合成器和真实输入法。

启动开发服务器后，打开 /tests/ime.html，等待 Windows 加载完毕后点击 Replay mobile keyboard，可检查模拟摄像头安全区和键盘边界、两种高度交替上报、瞬时零高度、捏合、快捷键和切换标签时的输入焦点。测试模拟键盘几何变化，手机浏览器的实际行为需在真机验证。

打开 /tests/keyboard-swap.html，连接后点 Replay keyboard swap 可检查 123 和 ABC 的切换方向、收放期间的输入焦点、键盘延迟、快速反向操作和窗口恢复后的底部位置。

打开 /tests/mobile.html，等待首次连接完成，在未放大的状态下点击 Replay touch input，即可回放控制栏拖动、单指移动、横纵滚动、缩放、切换模式、触控提示开关和手势取消。测试测量实际行和表头位移，并检查反向滚动复位。右侧示例点顶部键盘，再点 Toggle host resize 可以模拟 Android 宿主缩小可见高度，观察快捷键条是否贴底。打开 /tests/connection.html 可并排查看重连、首次连接和实际交互。/tests/window.html 可调整演示窗口大小并检查 display 事件。测试页不会进入生产构建，合成事件不覆盖手机系统对原生手势的拦截行为。

## 对接已有远程桌面

- `src/components/ConnectionBar.vue` 实现顶部控制栏。拖动中间的 Windows 标志时，位移超过阈值会取消该次轻点操作。
- `src/components/Session.vue` 处理视口、手势、指针坐标和物理键盘。用远端画布或视频层替换 `Desktop.vue`，保留外层的坐标变换。将本地 Desktop 方法调用换成对应的远端操作。
- `src/components/Keyboard.vue` 处理输入法和扩展键。组合键是一次语义事件，接入端需要按协议映射键码、按下、释放和修饰键。文本事件按 Unicode 处理。
- `src/lib/session.ts` 定义 RemoteInput 联合类型。可监听 Session 组件的 remote 事件，也可使用应用转发的浏览器事件。两者选一个以免重复发送。
- `src/App.vue` 的 connect、disconnect、send 和 thumbnail 分别对接实际连接、断开、输入与会话预览。使用实际服务返回的分辨率和剪贴板能力，替换演示计时器和本地模拟行为。Windows 部分没有 RDP 或 VNC 传输实现。
- 浏览器事件的 detail 包含 deviceId，指针坐标已经换算成远端像素。指针事件的 button 表示左键（0）或右键（2），buttons 表示事件后按住的键（0 无、1 左、2 右）。移动时保留按下状态，抬手或取消后释放。滚轮事件使用 deltaX、deltaY 表示逻辑像素，保留 delta 兼容原有纵向滚动。显示事件携带 width、height、scale、clipboard、dynamic 和 audio。当前演示在输入层把触控映射成指针与滚动，没有实现 Windows 原生多点触控透传。系统保留快捷键和手机输入法外观由设备决定。

```ts
import type { RemoteInput } from './src/lib/session'

function bindSession(handle: (id: string, event: RemoteInput) => void) {
  const listener = (raw: Event) => {
    const { deviceId, ...event } =
      (raw as CustomEvent<RemoteInput & { deviceId: string }>).detail
    handle(deviceId, event)
  }
  window.addEventListener('remote-input', listener)
  return () => window.removeEventListener('remote-input', listener)
}
```

## 参考与素材

交互参考[微软 Windows App 触控手势](https://learn.microsoft.com/en-us/windows-app/input-keyboard-mouse-touch-pen?tabs=android)、用户提供的 Android 手机截图、[Android 客户端控制栏说明](https://learn.microsoft.com/en-us/previous-versions/remote-desktop-client/remote-desktop-android#use-the-connection-bar)、[Windows App 安卓版操作截图](https://kantanmusen.sakura.ne.jp/202402/86_005.htm)和 [Microsoft Learn 手势说明](https://learn.microsoft.com/en-us/windows-app/input-keyboard-mouse-touch-pen?tabs=android)。屏幕中的文件、结果和时间仅为模拟数据。Windows 设置页包含输入、音频、剪贴板和分辨率，未接入摄像头和 RDP 网关。

组件来自 [shadcn-vue](https://www.shadcn-vue.com/)，基于 Reka UI。图标使用 Lucide、[Microsoft Fluent UI System Icons](https://github.com/microsoft/fluentui-system-icons) 和 [SVG Logos](https://github.com/gilbarbara/logos)。[Windows 11 桌面壁纸来源](https://multiplayer.net-cdn.it/thumbs/images/2026/05/04/windows11_leak_720_jpg_1600x900_crop_q85.jpg)。本项目为交互演示，与 Microsoft 无隶属关系。正式分发前可将 src/bloom.jpg 和品牌图标替换为自己的素材。
