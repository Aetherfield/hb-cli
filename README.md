# hb

LINUX DO 红包的命令行工具。一个命令行里看 lafish（hb.lafi.sh）、Unsnow（hb.unsnow.org）和 Drip（drip.abnt.it）的红包，
还能在终端里玩 lafish 上的「矿洞夺宝」。

我们支持 Linux.DO 社区与开放、友善、重视技术质量的开发者社区。

> 早期的个人项目，版本 0.x。接口随站点变化，可能随时需要跟着改。

## 它做什么，不做什么

**做**：

- **lafish**：登录、看红包信息、领一个红包（`hb claim`）、兑换你手上的口令（`hb claim --code`、`hb redeem`）、提交一次判定、`hb watch` 盯红包广场（直接领取的红包自动领、定时红包自动报名），以及在终端里玩矿洞夺宝（全屏界面，或一行一个命令的安静模式）。
- **发 lafish 红包**：一个，或者从表格一次发很多个，先存草稿、你确认了再开放（`hb send`）。
- **LDC**：用你自己在 LINUX DO Credit 集市里的应用付 LDC 给别人、查单，或者把应用填进 lafish 的商户配置（`hb ldc`）。
- **Unsnow**：用站点官方的只读接口查口令和红包链接、看广场、看自己发出和领到的记录。
- **Drip**：看广场和红包信息，按帖子或口令查找，领一个红包，用同样的表格批量发红包，看自己的雨额和流水（`hb drip`）。

**不做**，这是有意的：

- **不替你过人机验证。** 要 Cap 的红包，`hb` 在本机打开一个临时验证页，由你在自己的浏览器里点开始、完成，通过后接着提交同一次；Turnstile、reCAPTCHA 的红包，`hb` 把链接给你，你在原站领。`hb watch` 和 MCP 遇到任何人机验证都只给链接。
- **不猜口令、不替你挖矿。** 口令红包和代码判定红包 `hb watch` 只提醒不试；`hb claim --code` 和 `hb redeem` 只提交你给的那一个口令，一次；Unsnow 查错会累计，到阈值要在网页上验证，`hb` 会先在本地检查口令格式；矿洞夺宝的每一次挖掘都由你按键。
- **`hb kddb` 是手动客户端。** 每次挖掘、使用道具和交易都由你自己操作，不会自动连续挖；`hb mcp` 只在你授权的一批次数内挖。请遵守红包站和发包人的规则，不要用多个账号重复领取。
- **`hb watch` 只用个人令牌自动领和报名**：前台运行（Ctrl-C 停止），按站点限流低频看广场（间隔不少于 4 秒），遵循发红包人的「允许用令牌领」开关，名单上照常显示令牌标记。

## 安装

用包管理器：

```sh
# Windows（Scoop）
scoop bucket add hb https://github.com/Aetherfield/scoop-hb
scoop install hb/hb

# macOS、Linux（Homebrew）
brew install aetherfield/tap/hb

# 已有 Node.js 18 或更新（npm）
npm install -g @aetherfield/hb
```

升级分别是 `scoop update hb`、`brew upgrade hb` 和 `npm install -g @aetherfield/hb@latest`。新版公开后，包管理器里的版本会晚几分钟。

### .deb 和 .rpm

amd64 和 arm64 都有，装好就带 bash、zsh、fish 的补全。

Debian 和 Ubuntu 加上 apt 源以后，新版随 `sudo apt update && sudo apt upgrade` 一起更新：

```sh
sudo install -d -m 0755 /etc/apt/keyrings
curl -fsSL https://aetherfield.github.io/hb-cli/apt/hb.asc | sudo tee /etc/apt/keyrings/hb.asc >/dev/null
echo "deb [signed-by=/etc/apt/keyrings/hb.asc] https://aetherfield.github.io/hb-cli/apt stable main" | sudo tee /etc/apt/sources.list.d/hb.list
sudo apt update && sudo apt install hb
```

签名密钥的指纹是 `CA79 8046 8FE6 CBBE 6248 8741 74D8 42A2 28D8 7836`。

Ubuntu 22.04、24.04、26.04 和 26.10 也可以改用 [Launchpad PPA](https://launchpad.net/~aether25411/+archive/ubuntu/hb)，由 Launchpad 从源码编译。两个源选一个就行：

```sh
sudo add-apt-repository ppa:aether25411/hb
sudo apt install hb
```

不想加源，或者用 Fedora，就从 Releases 页面下载对应的文件（v0.2.4 起）：

```sh
sudo apt install ./hb_<版本>_linux_amd64.deb   # Debian、Ubuntu
sudo dnf install ./hb_<版本>_linux_amd64.rpm   # Fedora
```

这样装的不会随系统一起更新，新版要重新下载安装。没有 dnf 软件源，Fedora 上想自动更新，可以用 Homebrew。`.rpm` 没有 GPG 签名，可以用 `checksums.txt` 核对。

### 从源码安装

需要 [Go](https://go.dev/dl/) 1.26 或更新，并且 Go 的 bin 目录（`GOBIN`，或 `GOPATH/bin`）在 `PATH` 里。

```sh
git clone git@github.com:Aetherfield/hb-cli.git
cd hb-cli
./scripts/install.sh        # macOS / Linux
.\scripts\install.ps1       # Windows（PowerShell）
```

脚本会编译并装到 Go 的 bin 目录。版本号的格式是 `<major>.<minor>.<patch>+<构建日期>.<提交数>.g<短 sha>`，
比如 `0.1.0+20261115.2.g984f163`；大版本号写在仓库根目录的 `VERSION` 文件里，日期是 UTC。
直接 `go build` 的版本显示为 `dev+g<sha>`（工作区有改动时加 `.dirty`）。

### 下载压缩包

在仓库的 Releases 页面下载对应系统的压缩包（Windows 和 macOS、Linux 的 amd64 和 arm64 都有，
Windows 是 `.zip`，其余是 `.tar.gz`），用 `checksums.txt` 核对，把里面的 `hb` 放进 `PATH`。
从 v0.2.0 起，还可以用 [GitHub CLI](https://cli.github.com) 核对压缩包确实由本仓库的发版工作流编出：
`gh attestation verify <压缩包> -R Aetherfield/hb-cli`。程序没有代码签名，Windows 和 macOS 第一次运行时可能会提醒。

从 v0.2.1 起，在终端里用发布的版本时，hb 每天向 GitHub 查一次有没有新版（没查到就隔一小时再试），有就在命令结束后提示一行（用包管理器装的还会提示升级命令），不会自己下载或更新。
请求里没有账号信息。脚本、`--json`、`hb mcp` 和直接 `go build` 的版本不查。不想要就设环境变量 `HB_NO_UPDATE_CHECK=1`，或在 `config.toml` 里写：

```toml
[update]
check = false
```

平台：Windows 是主要的开发环境；macOS 和 Linux 在 CI 里跑 `go vet` 和 `go test`。macOS 有人在日常使用，但没有逐项验证过每个功能。

## 开始用

### lafish

```sh
hb login lafish        # 选一种登录方式，会话存进系统钥匙串
hb whoami              # 看各站点现在登录的是谁
hb watch               # 盯红包广场：直接领的红包自动领取，定时红包自动报名（Ctrl-C 停止）
hb watch --no-claim    # 只看广场提醒新红包，不自动领取或报名
hb watch --notify      # 要你自己动手的红包（口令、判定、人机验证）另外弹系统通知
hb notify add ntfy     # 这些通知也推到手机（ntfy 或 bark）
hb received            # 我领到和报名的红包，带金额和发放状态
hb sent                # 我发出的红包
hb balance             # 我的🐟额
hb send --title 晚上好 --amount 10 --count 20   # 发一个红包（要 cookie 登录）
hb send --file 红包.csv  # 从表格批量发
hb withdraw 10         # 把 10 🐟 转到自己的 LINUX DO Credit 账户（要 cookie 登录）
hb play <红包链接|id>   # 认出矿洞夺宝就进终端游戏；否则看文字信息
hb claim <红包链接|id>              # 领一个点一下就领的红包（先显示信息，你确认后提交一次）
hb claim <红包链接|id> --code 口令   # 在这个红包的页上兑换口令
hb redeem 口令                      # 首页口令兑换：先查匹配到哪些红包，你选定、确认后领一个
```

`hb login` 的方式：`token`（粘贴你在网页「我的 → 个人令牌」创建的 `hbp_…` 令牌，不用浏览器，也不用 cookie，推荐）、`ext`（浏览器扩展，用你日常浏览器里已有的登录，装一次）、`paste`（手动粘贴 cookie）、`clean`（独立的干净浏览器，登录一次）。不确定就直接运行，它会问。

`clone`（复制日常浏览器的 profile）**已弃用**：新版 Chrome / Edge 用「应用绑定加密」保存 cookie，复制出来的 profile 读不到登录，只能在弹出的窗口里重新登录，不如直接用 `clean`。Firefox 系不受影响，所以还留着，但不再推荐（见 #16）。

`ext` 用的浏览器扩展 hb session bridge 放在单独的仓库：[Aetherfield/hb-session-bridge](https://github.com/Aetherfield/hb-session-bridge)。运行 `hb login <站点> --method ext` 时，hb 会自己下载它固定的那个版本，核对 SHA-256，解压到配置目录，再告诉你在浏览器里「加载已解压的扩展程序」时选哪个目录；解压过同一个版本就直接用。自己下载了 zip 的话，用 `--ext-zip <文件>` 交给 hb 核对并解压；`--download-ext` 强制重新下载。扩展只和本机 `127.0.0.1` 上正在等待的 hb 通信，每次都要输入终端里显示的 6 位配对码。

用令牌登录前，先在网页「我的 → 个人令牌」创建一个（任何登录用户都能建，只显示一次）。用令牌要知道几件事（lafish 定的，
见 [LeUKi/hb 的设计文档](https://github.com/LeUKi/hb/blob/main/docs/personal-token-design.md) 第 8 节）：

- 令牌只管查看、领取、口令兑换、附带网页认人和写自己的判定器；**人机验证照样要做**：Cap 在 hb 打开的本机页面里由你完成，Turnstile 要到网页上领。发红包、转账和管理令牌要用 cookie 登录或者到网页上。
- 每分钟有次数限制，按账号算（建多少个令牌都一样）：读取 60 次、广场 20 次、领取和口令兑换合计 20 次、认人 20 次、写判定器 20 次。超了会回 429，
  hb 会告诉你要等多久，不会自动重试。
- 站长可以暂时关掉个人令牌，发红包的人也可以在某个红包上不允许用令牌领；这两种情况 hb 都会说明原因，这时到网页上操作。
- **用令牌领的红包，名单上名字后面会有一把灰色钥匙**，别人能看出这是脚本或客户端领的，不是在网页上点的。

系统通知（`hb watch --notify`）：

- 默认不弹。`--notify` 只弹要你自己动手的；`--notify=all` 连自动领到、报上名的也弹。想一直开着，在 `config.toml` 里写：

  ```toml
  [watch]
  notify = "manual"
  ```

- 开始时广场上已有的只合并弹一条；之后每一轮最多逐个弹 3 条，其余合并成一条。
- Windows：以 hb 的名字弹，点一下打开红包页。为此 hb 会在当前用户的注册表里登记 `HKCU\Software\Classes\AppUserModelId\Aetherfield.hb`，图标放在配置目录的 `icon.png`；不用了，两个都可以直接删。登记不了时显示为 Windows PowerShell。
- macOS：装了 [terminal-notifier](https://github.com/julienXX/terminal-notifier)（`brew install terminal-notifier`）就用它，点一下打开红包页，第一次要允许它发通知；没装就用系统自带的 `osascript`，点了不会打开红包。
- Linux：直接和桌面的通知服务（D-Bus）说话，hb 还开着的时候点一下打开红包页。桌面不支持点击的，把链接写在通知里。
- 系统开着勿扰，或者关掉了对应程序的通知，就看不到。终端里照常会写。用 `hb notify test` 试一下；macOS 和 Linux 的真实桌面上还没有试过。

转出🐟额（`hb withdraw`）：

- 和网页上的「转出」是同一件事：把你在 lafish 的🐟额转到你自己的 LINUX DO Credit 账户，不能转给别人，不用添加商户。每次先确认；`--all` 全部转出。
- lafish 不让个人令牌转出，要用 cookie 登录。平时用令牌的话，另开一个档案，`hb watch` 照旧用令牌：

  ```sh
  hb login lafish --method ext --profile web
  hb withdraw 10 --profile web
  ```

- Credit 会从到账里扣分发费，费率看 lafish 在 Credit 的等级，会变，`hb` 查不到；实际费率写在 Credit 那条记录的备注里（2026-12-20 转出 1 🐟 时是 8%）。
- 平台当天额度用完时顺延到第二天。没登录过 credit.linux.do 的账号收不到，🐟会退回。
- 断网不知道结果时，hb 用同一个请求编号再问一次，不会转两次；还不清楚就用 `hb balance` 看。

发红包（`hb send`）：

```sh
hb send --title 晚上好 --amount 10 --count 20          # 拼手气，10 🐟 分 20 份，直接领
hb send --title 晚上好 --amount 10 --count 20 --source LDC --mode 均分 --password 恭喜发财大吉大利
hb send --file 红包.csv --template 晚安.toml --check    # 只检查，什么都不发
hb send --file 红包.csv --template 晚安.toml            # 先建草稿，确认后一个一个开放
hb send --from <我发过的红包> --title 再来一个           # 照着以前的设置再发
hb send --from <我发过的红包> --save-template 晚安.toml  # 把以前的设置存成模板
hb send fields                                         # 全部参数和能填什么
hb send status                                         # 发到哪了
hb send resume <批次号>                                # 接着发没发完的
hb send export <批次号> --as 实况图 --copy              # 复制成能贴到论坛的样子
```

- lafish 不让个人令牌发红包，要用 cookie 登录；平时用令牌的话，和转出一样另开一个档案，加 `--profile web`。
- 钱可以从三个地方出：`🐟`（默认）、`LDC`（你在 lafish 配好的商户直发）、`积分:名称`（先在网页上填好密钥的三方积分）。LDC 和积分的余额 `hb` 查不到，不够时会发到一半停下。
- 表格第一行是参数名，一行一个红包，一次最多 100 个。支持 `.csv`、用 Tab 或 `|` 分列的 `.txt`、`.json`；Excel 存的 GBK 编码也能读。

  ```csv
  标题,总额,份数,口令
  第一个,10,20,
  第二个,5,10,恭喜发财大吉大利
  ```

- 每个红包都一样的参数写进模板：

  ```toml
  来源 = "🐟"
  截止 = "3d"
  广场 = true
  等级 = [2, 3, 4]
  领取前说明 = """
  可以写
  很多行"""
  ```

  同一个参数以表格为准，其次是命令里的，再次是模板，最后是 `--from`。空格子等于没写；写 `-` 是不要模板里的那一项。有的参数没有单独的选项，用 `--set 名字=值`。
- **没写口令就是直接领，谁拿到链接都能领。** 默认不上广场。
- 有一行写得不对就一个都不发，并且一次把所有问题说完。全部写对了才建草稿，列出每个红包和合计，你确认后才开放。开放以后，没有人领过才能提前结束。
- **不会重复发。** 断网、出错或者按了 Ctrl-C，用 `hb send resume` 接着发：建草稿用原来的请求编号，不知道开放了没有的先查再开。还有草稿没建时，它会重新读原来的文件，要带上当时的 `--template` 等选项；内容变了就不发。
- `hb send export` 把一批红包（或者写几个红包链接）导出成网页「分享」里的那几种，内容一样：

  | `--as` | 是什么 |
  |---|---|
  | `小程序` | 社区小程序，嵌入帖子，在帖子里直接领 |
  | `链接` / `链接口令` | 红包链接，或红包链接与口令，发到社区用 |
  | `实况图` | 嵌入帖子，实时更新 |
  | `网页`（默认）/ `网页口令` | 完整网址，或网址下面写着口令 |
  | `表格` | CSV，加 `--passwords` 多一列口令 |

  - 默认写到屏幕上；`--copy` 放进剪贴板，`--out <文件>` 写进文件。`--only 1-20` 只要其中一段。
  - 实况图用 `--size 300|360|420` 改大小；`--link post` 改成链到社区里的红包站主贴，也可以写别的 https 地址。好几张默认排成网格（`[grid]`），`--layout carousel` 是画廊，`none` 不排。画廊里放实况图还没有在论坛上试过。
  - 批次里的草稿默认不导出，`--drafts` 带上：别人能看到草稿，开放以后才能领。
  - 带口令的几种要用发红包的账号、cookie 登录。贴出去，口令就公开了。
- 批次记录存在配置目录的 `send` 里，有标题、金额和红包链接，没有口令。表格里的口令是明文，发完自己收好。
- `--yes` 不再询问，所以要先在 `config.toml` 里设上限，设了以后手动发也受它限制：

  ```toml
  [send."🐟"]
  batch = 20   # 一次最多
  daily = 50   # 一天最多（按这台电脑的记录、每个账号分开算）

  [send.ldc]
  batch = 100
  daily = 200
  ```

- 代码判定红包、定时开放和一次用好几个账号发还没有做，请到网页上发。

推到手机（`hb notify`）：

- `hb notify add ntfy` 填 `https://ntfy.sh/你的主题`，`hb notify add bark` 填 `https://api.day.app/你的key`，自己架的服务器也行。保存前先推一条测试。每种存一个，再加就是换掉；`hb notify remove` 删掉。
- 加了以后，`hb watch --notify` 弹什么就推什么。没有桌面的服务器上也能推。
- 推送会经过对应的服务器，红包标题、发红包的人和红包链接它都看得到。ntfy.sh 的主题默认没有密码，知道主题名的人都能看、能发，起个别人猜不到的；要访问令牌的主题加 `--token`。
- 地址和令牌存在系统钥匙串里，`hb notify list` 只显示服务器。推不出去不重试，终端里说一次。

领红包和兑换口令：

- 红包地址可以是链接、那串 14 个表情、UUID，也可以是从论坛帖子复制出来的表情代码（`/:red_envelope:/:chart_decreasing:…`）。
- 点一下就领的红包，`hb claim` 只用个人令牌领（和 `hb watch`、MCP 一样，名单上会标出来，发红包的人能关）；用 cookie 登录时请在网页上领。口令兑换用令牌或 cookie 都行。
- `hb claim` 和 `hb redeem` 每次只提交一次，先显示红包信息，问你确认；不是终端（脚本里）要加 `--yes`。失败不自动重试。
- 口令必须是 6–32 个汉字、英文字母或数字（lafish 的规则），不合格的 hb 不会发出去：错口令也算一次尝试，账号有冷却。
- `hb redeem` 先在全站查（只查不领，这一步也算一次尝试），匹配到多个时让你选，脚本里用 `--pick <序号>`。
  发红包的人关了首页兑换的红包查不到，这时用 `hb claim <红包> --code <口令>`。
- 遇到 Cap：hb 只在 `127.0.0.1` 开一个临时端口（5 分钟内有效），打开你的默认浏览器，你点「开始验证」后才运行原版 Cap。
  令牌和 cookie 留在 hb 进程里，不交给页面，也不发给 Cap。细节见 [Cap 本机验证](docs/cap-local.md)。

矿洞夺宝：

```sh
hb play "<红包链接>"                      # 全屏游戏
hb play "<红包链接>" --mode cli           # 安静的一行一个命令；d 3 4 挖第 3 行第 4 列，s 状态，m 地图，b 清屏
hb play "<红包链接>" --mode cli -x "d 3 4"  # 只执行一条就退出
hb assets fetch                          # 可选：取 Minecraft 原版图标（约 28 MB，下载后核对哈希）
```

奖池能中途加注（判定器第 15 版起）：全屏游戏里会提示谁加了多少；奖池分完后有人加注，没领取的人可以接着挖。没看到更新时按 `r` 刷新。

地图大了不好找：`n` / `N` 跳到下一个 / 上一个火把、流浪商人或宝库，`f` 选只找哪一种；行模式里是 `find`。只找游戏已经给大家看的东西，只移动光标。

流浪商人的摊子也是一张卡：↑↓ 选一行，回车后按 `y` 成交。打火石从道具栏拿起，对准一格没挖开的：是 TNT 就炸开周围 3×3，不是就白用掉。行模式里是 `trade <第几行> y` 和 `u fl <行> <列>`。

全屏游戏里也能用鼠标，作用和按键一样，不多不少：

- 点一格：光标放过去；拖动是瞄准，松手不会挖；在光标已经停着的那一格上再点一下才挖（或按回车），所以手滑点错不会挖。
- 左边的「矿图」是整个矿洞的布局：每张卡一块，按它在矿洞里的位置摆（颜色是群系，下面的条是挖了多少，亮的是你现在这张）。点一块就去那张卡，在图上拖动是平移，滚轮上下移；挖还是在右边那张卡上点格子。
- 鼠标会让终端不能直接选文字：按住 Shift 再选，或者启动时加 `--no-mouse`。
- 没在真实终端里逐个试过：点击位置是按布局算的，不同终端、字体、缩放下如果点歪了，请用 `--no-mouse` 退回键盘，并告诉我。

### Unsnow

先在网页「我的 → 认证令牌」创建令牌（`hbr_…`，只显示一次，每个账号一个），然后：

```sh
hb login unsnow                 # 粘贴令牌；也可以 --token-stdin 从标准输入读
hb unsnow me                    # 令牌属于谁，口令查错次数和验证状态
hb unsnow check <口令|链接|编号>  # 这个红包现在能不能领（不会领取）；能领就给出链接
hb unsnow plaza                 # 公开红包广场
hb unsnow sent                  # 我发出的红包
hb unsnow received              # 我已到账的红包
```

触发口令验证（403）时 `hb` 会给出验证链接并停下；遇到 429 会说明要等几秒；任何错误都不会重试。

### Drip

看广场、红包信息和查找都不用登录；看雨额、领取和发红包要先登录：

```sh
hb drip square                  # 公开红包广场，每人列一个
hb drip square --by <用户名>    # 这个人还能领的全部红包
hb drip show <链接|编号>        # 还剩多少、谁领到了
hb drip topic <帖子链接|编号>   # 一个 LINUX DO 帖子里的红包
hb drip find <口令>             # 这个口令能开哪些红包（不会领取）
hb drip live <链接|编号>        # 看着一个红包，有人领到就显示
hb drip checks                  # 站点现在开着哪些人机验证

hb login drip                   # 个人令牌（推荐），或者独立浏览器、粘贴 cookie
hb drip claim <链接|编号>       # 领一个，口令红包加 --code <口令>；hb claim <Drip 链接> 也行
hb drip balance                 # 我的雨额
hb drip records                 # 我的雨额流水（最近 50 条，要 cookie 登录）
```

令牌在 [接入 → 令牌](https://drip.abnt.it/connect?tab=tokens) 建。要发红包的话，建的时候打开「发红包」并填每日上限。

一次只领一个，你确认后提交一次，失败不会自动重试。提交后没收到答复时，先用 `hb drip show` 看有没有领到，再决定要不要重领。
用 cookie 登录时，要人机验证的红包得到网页上领；用令牌不用验证，但发红包的人可以不让令牌领。
`hb watch` 和 `hb mcp` 不管 Drip；转入和转出请到网页上。浏览器扩展暂时读不到 Drip 的登录。

下面这些只认网页登录的 cookie，令牌做不了。平时用令牌的话，另开一个档案（`hb login drip --method clean --profile web`），运行时加 `--profile web`：

```sh
hb drip sent                    # 我发的；hb drip got 是我领到的
hb drip close <链接|编号>...    # 提前结束，没领完的退回；--batch <批次号> 结束整批
hb drip add-code <链接|编号> <口令>...  # 给口令红包再加几个口令
hb drip payout <链接|编号>      # LDC 或积分红包付不出去时，充值以后马上补发
hb drip points                  # 能用来发红包的三方积分，存了哪些密钥
hb drip transfer @neo 5         # 转 5 雨额给 @neo，也可以写卡号
```

- 结束了的红包不能再打开，所以会先列出每个还剩多少，你确认后才动手。
- **转账收不回来。** `hb` 先找出对方是谁，你在终端里确认了才转，没有跳过确认的选项。每笔有自己的单号，站点对同一个单号只转一次；没收到答复时，用 `--id` 加上给出的单号再运行一次，不要重新转。

发红包（`hb drip send`），表格、模板和 `--set` 的写法跟 [`hb send`](#lafish) 一样：

```sh
hb drip send --title 晚上好 --amount 10 --count 20       # 拼手气，10 雨额分 20 份，直接领
hb drip send --file 红包.csv --template 晚安.toml --check # 只检查，什么都不发
hb drip send --file 红包.csv --set 最低等级=2             # 批量发，一次最多 100 个
hb drip send fields                                      # 全部参数和能填什么
hb drip send status                                      # 发到哪了
hb drip send resume <批次号>                             # 接着发没发完的
hb drip send export <批次号> --as 帖子 --copy             # 导出：网页（一行一个链接）| 帖子（带标题的列表）| 表格
```

- **Drip 没有草稿，发出去就能领。** 整批先检查，有一行不对就一个都不发；列出每个红包和合计，你确认后才一个一个发。想晚点开抢，写上 `定时开放`，最晚 7 天后。
- 来源是 `雨额`（默认）、`LDC`（你在 Drip 配好的商户直发）或 `积分:名称`（用你存在 Drip 的密钥，从那个网站的账号付）。令牌只能发雨额，另外两种要用 cookie 登录，可以另开一个档案，加 `--profile web`。
- 参数名和 `hb send` 通用，`hb` 在 Drip 上还不支持的（比如附带网页、指定的人）会报错，不会悄悄忽略。Drip 多了 `最低等级`、`口令提示`、`定时开放`、`上下浮动`、`封面` 和 `自选链接`；截止只能是 1h、6h、24h、3d、7d。
- **不会重复发。** 每个红包有自己的单号，Drip 对同一个单号只发一个。断网、出错或者按了 Ctrl-C，用 `hb drip send resume` 接着发，要带上当时的 `--template` 等选项；内容变了就不发。
- 批次记录和 `--yes` 的上限也和 `hb send` 一样，雨额写 `[send.drip]`。两个站分开算，LDC 的上限也是每个站各算各的。

### 打飞机（zyese.xyz）

[打飞机](https://zyese.xyz) 是一个打字游戏。Luminet 为 hb 开了 OpenAPI，并登记了一个应用（`client_id` 写在 `internal/zyese/oidc.go`）。

```sh
hb zyese login              # 浏览器里登录 Luminet Auth（授权码 + PKCE，回调 http://localhost:1423/callback）
hb zyese me                 # 我是谁、应用是否获准、能玩哪些模式
hb zyese stats              # 我的战绩
hb zyese rank [daily|yesterday|all-time] --mode en|zh|ja
hb zyese play --mode en     # 全屏开一局；Esc 暂停，Ctrl+C 按两次放弃
hb zyese logout
```

- 要先把 Luminet 账号绑定 LINUX DO，并且在 zyese.xyz 用 LINUX DO 登录过一次。少了哪一步，hb 会直接告诉你去哪里补。
- 游戏在服务器上跑，hb 只把你敲的每个字符转发过去。中文、日文模式下，输入法上屏的每个字各算一个键。
- hb 不代打，不接受粘贴，不伪造按键时间，也不上报分数。成绩进网站的共享排行榜，标记为第三方应用。
- 访问令牌和刷新令牌存在系统凭据库里，快到期时自动刷新；刷新失败就删掉，要你重新登录。
- 断线后会在约两分钟内用同一局重连，没确认的按键按原序号重发。

### 写判定器

lafish 的代码判定器可以在自己的编辑器里写。一个判定器是一个目录：`judge.js`（代码）、`tests.json`（测试）、`judge.json`（名字和编号）。

```sh
hb judge init 猜口令              # 新建目录，里面是能跑的示例
hb judge check 猜口令             # 在站上跑测试，不保存
hb judge deploy 猜口令            # 跑测试并部署成新的一版，编号写回 judge.json
cd 猜口令; hb judge try --input "hello world"   # 试一次，不花钱
hb judge pull <编号或网页地址>     # 把代码拿到本地；别人的要公开了才拿得到
```

- 个人令牌和 cookie 登录都能写自己的判定器。`listing`（判定器广场）和 `notice`（公告）只认 cookie 登录。
- **代码公开以后收不回来**：加入广场会把代码一直公开，所以 `hb` 会先问你。`deploy` 新建的判定器都是「结束后公开」、不进广场。
- 每天能部署几次由站长定。`check` 第一次跑的新代码也算一次，同样的代码再跑不算。
- 测试没过的版本也会留下，但不能拿来发红包。新版本要你在网页上用它开一个红包，别人才用得到。
- `pull`、`init` 不会覆盖已有的文件，除非加 `--force`。别人的测试拿不到；拿来改之前先读一遍代码。

### LDC

用你自己的集市应用（credit.linux.do → 集市）付 LDC。钱从应用主人的余额出。

```sh
hb ldc add shop                  # 填 Client ID 和 Secret；核对通过才保存
hb ldc pay neo 10                # 付 10 LDC 给 @neo，先显示对方资料，你确认后才付
hb ldc pay neo 10 --id 1         # 自己填数字 ID
hb ldc add lafish --owner neo    # 再存一个别人的应用，记下它的主人
hb ldc transfer lafish shop 10   # 从 lafish 的主人付 10 LDC 给 shop 的主人
hb ldc import apps.txt           # 从文件一次存好几个应用
hb ldc order                     # 这台电脑付过的单
hb ldc order <单号>              # 向 Credit 查一笔
hb ldc order <单号> --resend     # 结果不明的，用原单号再发一次
hb ldc link shop                 # 把应用填进 lafish 的商户配置
hb ldc contacts                  # 通讯录
```

- **Client ID 和 Secret 就能花钱**，所以只填自己的应用，或者主人同意你用的应用。拿到 Secret 的人能花光主人的余额。Secret 存在系统钥匙串里；没有钥匙串时会存进一个没有加密的文件，`hb` 会提醒。
- `import` 的文件一行一个应用：`别名, Client ID, Secret[, 主人用户名[, 主人数字 ID]]`，用逗号、空格或 Tab 隔开，`#` 开头的行不管。有一行写得不对就一个都不保存；都写对了再逐个向 Credit 核对，没通过的不影响其他的。**这个文件里的 Secret 没有加密**，导入完就删掉，别放进 git 或网盘。
- Credit 要用户名和数字 ID 都对得上才付。`hb` 依次从通讯录、lafish 找数字 ID，都没有就问你。lafish 只查得到登录过它的人，并且你要先登录 lafish。付成功的人会记进通讯录。
- `pay` 只付给人。名字和已存的应用别名相同时 `hb` 会拒绝：要付给那个人就写 `@名字`，要付给应用的主人就用 `transfer`。
- `transfer` 的两个参数都是应用别名，两个应用要属于不同的人。应用没有单独的余额，钱从前一个应用的主人付到后一个应用的主人。Credit 查不到应用的主人是谁，`hb` 用的是你填的用户名和数字 ID（`--owner`、`--owner-id`），确认前请核对。
- **不会付两次。** 每笔先在本机记下单号再发出，Credit 对同一个单号只收一次。断网或者回答看不懂时，`hb` 拿原单号去查；还查不清就标成「不明」，同一个人同样的数量在弄清以前不能再付。
- 付款默认要你在终端里确认。`--yes` 不再询问，所以要先在 `config.toml` 里设上限，设了以后手动付款也受它限制：

  ```toml
  [limits]
  per_command = 10   # 单笔最多
  daily = 50         # 一天最多（按这台电脑的记录算）
  ```

- 手续费由 Credit 按应用主人的支付等级从对方到账里扣，`hb` 查不到具体是多少。
- `hb ldc link` 会把 Secret 交给 lafish，要用 cookie 登录。一个 Client ID 在 lafish 只归第一个填它的账号，之后换不了。
- 终端支持 Sixel 时（比如 Windows Terminal 1.22 以上），付款前会显示对方的头像；不支持就只有文字。
- 余额、流水、转账和 Credit 自带的红包要网页登录和支付密码，这里没有做。`hb mcp` 也没有付款和发红包的工具。

## 命令

| 命令 | 作用 |
|---|---|
| `hb login [站点]` / `hb logout [站点]` | 登录并保存会话 / 删除已保存的会话 |
| `hb whoami` | 各站点当前登录的身份 |
| `hb square` | 看一眼 lafish 红包广场，不领取（`--status`、`--type`、`--limit`） |
| `hb watch` | 盯 lafish 红包广场，自动领取与定时报名（`--interval`、`--no-claim`、`--no-register`、`--notify`） |
| `hb notify add\|list\|remove\|test` | 把 `hb watch` 的通知推到手机（ntfy、Bark），发测试通知 |
| `hb received` / `hb sent` | 我在 lafish 领到和报名的红包 / 我发出的红包（`--status`、`--limit`） |
| `hb balance` / `hb withdraw <数量>` | 看 lafish 的🐟额 / 转到自己的 LINUX DO Credit 账户（`--all`、`--yes`） |
| `hb send` / `hb send fields\|status\|resume\|export` | 在 lafish 发红包，一个或从表格批量发（`--file`、`--template`、`--from`、`--check`、`--draft`） / 看参数、看进度、接着发、导出去分享 |
| `hb play <红包>` | 玩一个 lafish 红包（`--mode auto\|tui\|cli\|text`） |
| `hb judge init\|check\|deploy\|try\|pull\|mine\|square\|withdraw\|listing\|notice` | 在本地写 lafish 代码判定器 |
| `hb kddb <红包>` | 直接进矿洞夺宝（等价于识别为矿洞夺宝的 `hb play`） |
| `hb assets fetch\|check\|clean` | 取、核对、删除 Minecraft 图标 |
| `hb unsnow me\|check\|plaza\|sent\|received` | Unsnow 的只读查询 |
| `hb drip square\|show\|topic\|find\|live\|checks\|claim\|balance\|records` | 看和领 Drip 的红包，看自己的雨额 |
| `hb drip sent\|got\|close\|add-code\|payout\|points\|transfer` | 管自己的 Drip 红包，转雨额（要 cookie 登录） |
| `hb drip send` / `hb drip send fields\|status\|resume\|export` | 在 Drip 发红包，一个或从表格批量发 / 看参数、看进度、接着发、导出链接 |
| `hb zyese login\|me\|stats\|rank\|hell\|event\|play\|logout` | 打飞机打字游戏（Luminet OpenAPI） |
| `hb ldc add\|import\|apps\|remove\|pay\|transfer\|order\|link\|contacts` | 用集市应用付 LDC，或在两个人的应用之间转 |
| `hb doctor` | 检查配置、浏览器、网络可达和时钟 |

全局选项：`--json`（输出 JSON，键名始终是英文，不含密钥）、`--profile <名>`。`hb <命令> --help` 有每个命令的详细说明。

## Tab 补全

niubash（`niu`）：把下面这段加到 `~/.niubashrc`。niubash 的 Tab 目前不执行 bash 的 `complete -F` 函数，所以不能用
bash 的补全脚本，`hb completion niu` 输出的是 niubash 自己的 compdef 协议脚本；它也读不了 `source <(...)`，所以用 `eval`。

```sh
if command -v hb >/dev/null 2>&1; then
  __hb_c=$(hb completion niu 2>/dev/null)
  case "$__hb_c" in "# hb "*) eval "$__hb_c" ;; esac
  unset __hb_c
fi
```

之后新开的 niubash 里，`hb <Tab>` 补命令，`hb login <Tab>` 补站点名，`--method`、`--mode`、`--render`、`--browser` 补取值。
**口令、链接和红包编号不会被补全**，补全不该帮人猜口令（但 niubash 在 hb 没给候选时会退回成文件名补全，这一层 hb 管不到）。

其他 shell：`hb completion bash|zsh|fish|powershell`，用法见各自的 `--help`。

## 给 AI 助手用（MCP）

`hb mcp` 是一个 MCP 服务，让 Claude Code 这类助手查红包，并在你明确要求时领**一个**「点一下就领」的 lafish 红包。

```sh
hb login lafish --method token     # AI 领取只认个人令牌（见上面的说明）
claude mcp add hb -- hb mcp        # 注册到 Claude Code
cp -r skills/hb-red-packet ~/.claude/skills/   # 配套的 Skill：规定助手该怎么做
```

| 工具 | 作用 |
|---|---|
| `whoami` | 各站登录的账号 |
| `lafish_packet` | 看一个 lafish 红包：状态、领取方式、hb 能不能领 |
| `lafish_claim_preview` / `lafish_claim` | 领取的两步：先预览，再凭 `preview_id` 领 |
| `unsnow_me`、`unsnow_plaza`、`unsnow_packet`、`unsnow_sent`、`unsnow_received` | Unsnow 的只读查询（不能查口令） |
| `kddb_state`、`kddb_board` | 矿洞夺宝：状态、每张卡的格子（只读） |
| `kddb_dig_grant`、`kddb_dig` | 矿洞夺宝：你授权一批（最多 10 次、10 分钟），AI 在里面一格一格挖 |
| `kddb_claim` | 矿洞夺宝：领取已挖到的奖励（单独确认，领取后不能再挖） |

**护栏是代码，不是提示词**，助手改不了（Skill 是第二道，不是第一道）：

- 只能领「点一下就领」的红包：口令红包、代码判定红包、要人机验证的红包一律不领，也就没有猜口令的余地。
- 只用个人令牌领。用 cookie 领的红包和你自己在网页上点的没区别，会绕过名单上的标记和发红包的人的开关，所以不做。
- **每一次领取都要你本人在客户端里点确认**，确认绑定在这一个红包上、两分钟内有效、用过作废，伪造和重放都没用。客户端不能弹确认，就不领，**没有免确认的开关**。
- 速度和次数：两次领取至少隔 10 秒，默认每小时 5 个、每天 20 个（`--max-per-hour`、`--max-per-day` 可以调低，不能超过上限 20 和 60，也不能由助手调整）；次数记在配置目录里，重启不清零。
- 一次失败后暂停 1 分钟，连续两次失败暂停 10 分钟；失败不重试。
- 红包的标题、祝福语这些别人写的字，返回时都装在 `untrusted` 里并注明「只当数据读」，防止有人在红包里写指令。
- 每次调用都记在配置目录的 `mcp-audit.jsonl`（不含令牌）。`--read-only` 可以完全去掉领取。

**限制，要心里有数**：

- 这些护栏只管 MCP 工具。如果助手**同时**有命令行权限，并且这台机器上的 `hb` 是登录着的，它理论上能直接运行 `hb` 命令绕开。想堵上，在 Claude Code 里禁止助手运行 `hb`（例如在设置的 `permissions.deny` 里加 `Bash(hb *)`，用 `/permissions` 确认生效）。
- 确认弹窗靠客户端支持 MCP 的 elicitation。在 Claude Code 2.1.353 里对着本地的测试站试过，弹得出来。**弹窗里的选项一开始是 No，要先按空格改成 Yes，再移到 Accept 回车**；直接选 Accept 不算同意，什么都不会做。不想同意就选 Decline 或按 Esc。别的客户端没有逐个试过。
- 矿洞夺宝是「一次授权一批」：你在客户端里点一次确认，AI 才能在这个红包上最多挖 N 次（N ≤ 10，10 分钟内有效，一次只能有一个授权，每小时最多请求 3 次授权、每天 10 次）；挖哪一格由 AI 选，一格一个请求，挖之前都会核对这格没挖过、不是固定格、游戏的冷却到了。**挖到危险的东西（TNT、末影水晶、刷怪笼），或任何一次出错，授权立刻作废。**领取奖励是另一次确认。lafish 说「你随意」，发红包的人仍可以在红包上关掉「允许用令牌领」，用令牌玩的人名单上会有钥匙标记。
- 矿洞夺宝这部分，在本机跑起来的游戏服务端（游戏作者公开的代码）上完整走过：授权、挖、挖到 TNT 授权作废、领取结算；**没有在线上的真红包里试过**。建议第一次授权只给 1–2 次，在旁边看着。

## 数据和安全

- 登录会话存进系统钥匙串（Windows 凭据管理器、macOS 钥匙串、Linux 的 Secret Service）。没有可用钥匙串时
  （比如没有桌面环境的 Linux）改存到 `<配置目录>/sessions.json`，只有你能读（权限 0600），**但没有加密**，
  `hb login` 会提示一次。
- 配置目录默认是系统的用户配置目录下的 `hb`，用 `HB_HOME` 改。
- `hb` 不输出请求日志，`--json` 的输出里也没有 cookie、令牌或密钥。
- 如果你保存了浏览器抓包（HAR）来研究接口，里面有你的 cookie 和凭据：别提交、别分享。仓库的 `.gitignore` 已排除 `*.har`。

### 矿洞夺宝的遥测

在官方的矿洞夺宝里，hb 会告诉 hb 的作者你这一局用 hb 操作了几次，默认开启，开局时会提示。成功挖一下、用一次道具各算一次，只打开看看不会发。第一次操作后马上发，之后最多 15 秒发一次，退出时补上剩下的。

- **发什么**：红包编号、你的用户编号、操作次数、这次运行的随机编号（防止重复计数），以及用的是哪种 hb：`hbcli`（自己在终端里玩）或 `hbclimcp`（通过 `hb mcp`）。
- **怎么确认是你**：请求带着红包站为这一局签的身份令牌，里面还有你的用户名和等级。接收的服务器（`hb-telemetry.abnt.it`）只用它核对编号，不保存。游戏站已经用掉它的一次性编号，不能再拿它进游戏。
- **不发什么**：挖了哪里、挖到什么、领了多少、你的登录和 hb 的版本。
- **存多久**：90 天。
- **谁能看**：谁都能查。知道红包编号和用户编号，就能用 `https://hb-telemetry.abnt.it/usage?hb=<红包编号>&uid=<用户编号>` 查到这个人在这局用每种 hb 操作了几次。接口和别的客户端怎么接入见 [docs/kddb-telemetry.md](docs/kddb-telemetry.md)。
- **能说明什么**：有记录，说明这个账号在这局报过用 hb，次数可能比实际少（没发到或被强行关掉）；没有记录不说明没用，可能是关了、版本旧或没发到。

发不出去不影响游戏。不想要就设环境变量 `HB_NO_TELEMETRY=1`，或在 `config.toml` 里写：

```toml
[telemetry]
enabled = false
```

### 环境变量

| 变量 | 作用 |
|---|---|
| `HB_HOME` | 配置和会话的目录 |
| `HB_LANG` | 设成 `en` 切到英文提示（默认中文） |
| `HB_BROWSER` | 登录用的浏览器：`chrome`、`edge`、`brave`、`vivaldi`、`chromium`、`firefox`、`librewolf`、`zen`，或 exe 路径 |
| `HB_NO_TELEMETRY` | 设成 `1` 关掉矿洞夺宝的遥测 |
| `HB_ASSETS` | Minecraft 图标的缓存目录 |
| `HB_LAFISH_ORIGIN` | 开发用：让 hb 连另一个 lafish 站点，比如 `http://127.0.0.1:4195`。只接受 https，或本机的 http |
| `HB_LAFISH_CAP_ORIGIN` | 开发用：那个站点的 Cap 地址，领要 Cap 验证的红包时需要 |
| `HB_CREDIT_ORIGIN` | 开发用：让 `hb ldc` 连另一个 Credit。应用、通讯录和付款记录按站点分开存，线上和测试不会混用 |

设了 `HB_LAFISH_ORIGIN` 以后，每条命令都会在 stderr 标明连的是测试站。登录按站点分开存，线上的登录不会发给测试站，
反过来也一样；`hb mcp` 的领取次数和记录也分开算。浏览器扩展只能读线上站点，测试站请用 `--method token`、`paste` 或 `clean`。

## 开发

```sh
go build ./...
go vet ./...
go test ./...
```

### 本地测试站

不用连线上，也不用 LINUX DO 账号：

```sh
node scripts/dev-site.mjs          # 第一次会下载并安装，之后直接启动；Ctrl+C 停止
node scripts/dev-site.mjs --seed   # 站点开着时，再造一批红包和一个新令牌
```

它运行固定版本的 [LeUKi/hb](https://github.com/LeUKi/hb)：网页、接口、数据库和 Cap 都是真的，LINUX DO 登录和 LDC 是它自带的替身。
启动后会造好直接领、口令、Cap、Turnstile、不让令牌领等几种红包，并打印怎么让 hb 连过来、怎么跑集成测试。

需要 git、Node 22.20 以上和 [Bun](https://bun.sh)，占大约 700 MB，默认放在 `.dev-site`，用 `HB_DEV_SITE_DIR` 改。
要用到本机的 4187、4195、4196、4197 端口。

测不到的：真的 LINUX DO 登录、Turnstile 和 LDC 到账，以及线上的令牌限流。

- [`docs/api-notes.md`](docs/api-notes.md)：各站接口的整理，标明哪些来自源码、哪些来自抓包、哪些还没验证。
- [`docs/THIRD_PARTY.md`](docs/THIRD_PARTY.md)：用到的别人的协议和文件，以及 Minecraft 素材为什么不随 hb 分发。

### 发版

改仓库根目录的 `VERSION`（`<major>.<minor>.<patch>`）并提交，然后打同名标签：

```sh
git tag v0.2.1 && git push origin v0.2.1
```

`release` 工作流会核对标签和 `VERSION` 一致，跑 `go vet`、`go test`，用 goreleaser 编出六个平台的压缩包，附到一个**草稿**
Release 上；看过之后手动发布。`hb --version` 显示的是 `<VERSION>+<构建日期>.<提交数>.g<短 sha>`，压缩包文件名只用标签的版本号。

## 许可

[MIT](LICENSE)。

hb 和 Minecraft、Mojang、Microsoft、LINUX DO、lafish、Unsnow 都没有隶属关系。Drip 和 hb 是同一位作者做的。
