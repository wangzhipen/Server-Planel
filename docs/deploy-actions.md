# 用 GitHub Actions 自动部署

`.github/workflows/deploy.yml` 取 CI 已用 `deploy/build-release.sh` 打好的发布包（没有就自己构建），通过 SSH 传到面板服务器，再执行包里的 `deploy/upgrade.sh`。升级前先备份数据库，健康检查不过会自动回滚（见 [upgrade.md](upgrade.md)）。

## 什么时候会部署

- **手动**：仓库 **Actions → Deploy → Run workflow**，选分支后运行。
- **CI 不过不部署**：部署的代码必须是 CI 测过并通过的。
  - 合并 PR 产生的提交：如果 PR 分支合并前已经包含 main 的全部内容，合并后的代码就和 PR 上测过的完全一样（gate 会核对两边的代码树），部署直接开始，不再等 main 上把 CI 重跑一遍。
  - 其他情况（PR 分支落后于 main、直接推送、PR 上的 CI 没过）：照旧等这个提交在 main 上的 CI 跑完，失败就停在 gate 这一步，服务器不动。
  - 想走快的那条路，合并前在 PR 页面点 **Update branch**，或在仓库设置里打开 “Require branches to be up to date before merging”。
- **合并到 main 后自动**：只有仓库变量 `AUTO_DEPLOY` 设为 `true` 才会。没设时，推送到 main 只会留下一条跳过的记录。
- 只改文档（`docs/`、`*.md`）或验收材料的提交不会触发自动部署。
- 同一时间只跑一个部署；新的合并会排队，不会打断正在升级的那次。

版本号按面板约定生成：`v<x.y.z>-<提交前 8 位>-r<N>`。`x.y.z` 取仓库根目录 `VERSION` 文件里的产品版本（去掉 `-rc.1` 这类预发布后缀），`N` 取 `internal/changelog/changelog.json` 里最大的发布号。要换 `x.y.z`，改 `VERSION`（同时改 `frontend/package.json`，CI 会检查两者一致），见 [versioning.md](versioning.md)。以前的仓库变量 `RELEASE_LINE` 已不再使用，设了也不起作用。同一个提交已经在运行时，再部署一次会直接跳过。

升级成功后，`release` 任务会以这个版本号建一个 GitHub Release（已存在就覆盖附件），把发布包 `<版本号>.tar.gz` 作为附件挂上去。React 界面（`web/static/react`）不在 git 里，每次由构建现做，所以要找回某次部署的界面，从这里下载发布包。

## 部署为什么快

- **不重复构建**：推送到 main 时，CI 的 `package` 任务在跑测试的同时就把这个提交的服务器发布包打好（和部署同一个版本号，见 `deploy/ci/release-version.sh`）。部署直接取用这个包，只在设置了 `DESKTOP_UPDATE_KEY` 时补上 Windows 客户端（`deploy/ci/add-desktop-client.sh`，签名密钥只在部署工作流里）。CI 没有这个包（旧提交，或包已过 7 天保留期）时，部署自己完整构建一次。
- **编译缓存**：Go 模块、Go 编译缓存和 `build/cache`（构建好的网页和客户端界面）由 CI 的 `package` 任务保存，部署自己构建时读取，只重新编译改过的部分。
- **只传变化的部分**：服务器在部署用户目录下的 `server-panel-deploy/stage` 保留上一次解开的发布包，`deploy/ci/upload-package.sh` 先用 rsync 列出和它不同的文件，再把这些文件按大小分到 4 条连接同时传，每个文件只发送不同的部分（每次发布大多是换了版本号的同一批程序，网页资源也大多没变），卡住的连接重试时接着已传的部分继续；最后一遍补齐删除的文件，按发布包的 SHA-256 清单逐个核对文件。第一次部署，或者服务器或 GitHub 一侧没有 rsync、两次都传不完时，自动改回下面的整包上传。`stage` 大约占一个解开的发布包的空间。CI 每次用本机的 ssh 服务把这三种情况都跑一遍（`deploy/ci/test-upload.sh`）。
- **分段并行上传（整包时）**：GitHub 到服务器的单条连接大约 1 MB/s，偶尔会卡住十几分钟。`deploy/ci/upload-package.sh` 把发布包切成 4 段同时传，每段 150 秒没传完就重传（最多 3 次），服务器拼好后核对整个包的 SHA-256。整个上传步骤最多 21 分钟。
- 换更强的压缩不划算：xz 只比现在的 gzip 小约 20%（89 MB 到 72 MB），却要多花两分钟以上压缩。

## 服务器上要准备的

前提：面板已经用 `deploy/install.sh` 装过一次，`/opt/server-panel/current` 存在。服务器是 x86_64 的 Linux，带 systemd（发布包里的面板只有 amd64 版本）。

1. 建一个部署用户，例如 `deploy`，只允许密钥登录。
2. 在你自己的电脑上生成一对没有口令的密钥：`ssh-keygen -t ed25519 -N '' -f panel-deploy`，把 `panel-deploy.pub` 的内容加到服务器 `~deploy/.ssh/authorized_keys`。
3. `upgrade.sh` 必须以 root 运行，所以部署用户要能免密码 sudo：用 `visudo -f /etc/sudoers.d/server-panel-deploy` 写入 `deploy ALL=(root) NOPASSWD: ALL`。
   能以 root 运行升级脚本就等于拥有 root，这个账号和私钥要按 root 的标准保管。直接用 root 登录也可以，这时不需要 sudo。
4. 如果 `/etc/sudoers` 里有 `Defaults requiretty`（较老的 CentOS），要为这个用户关掉：`Defaults:deploy !requiretty`。

## 仓库 Secrets

在仓库 **Settings → Secrets and variables → Actions → New repository secret** 添加。不要把这些发到聊天或提交进代码。

| 名称 | 必填 | 内容 |
| --- | --- | --- |
| `SERVER_HOST` | 是 | 服务器 IP 或域名 |
| `SERVER_USER` | 是 | 部署用户名，例如 `deploy` |
| `SSH_PRIVATE_KEY` | 是 | 上面 `panel-deploy` 私钥文件的全文 |
| `SERVER_PORT` | 否 | SSH 端口，默认 22 |
| `SERVER_KNOWN_HOSTS` | 建议 | 服务器的主机公钥，在自己电脑上运行 `ssh-keyscan -p <端口> <服务器>` 的输出。不填时会信任当次连接看到的公钥，并在日志里给出警告 |
| `DESKTOP_UPDATE_KEY` | 否 | Windows 客户端的更新签名密钥（`desktop/tools/signupdate` 生成的 base64 密钥文件全文）。不填时发布包不带客户端，已安装的客户端不会提示更新。必须是已发布客户端信任的那把密钥（构建当前客户端的机器上的 `~/.server-panel/desktop-update.key`），换成新密钥部署会直接失败，因为旧客户端会拒绝它签的更新 |
| `WINDOWS_CODESIGN_PFX` | 否 | 购买的代码签名证书，`.pfx` 文件转成 base64 的全文（`base64 -w0 证书.pfx`）。见 [packaging/README.md](../packaging/README.md) |
| `WINDOWS_CODESIGN_PASSWORD` | 否 | 上面 `.pfx` 的密码 |

## 仓库变量（Variables 标签页）

| 名称 | 作用 |
| --- | --- |
| `AUTO_DEPLOY` | 设为 `true` 后，每次合并到 main 自动部署 |
| `PANEL_PUBLIC_URL` | 建议。面板对外的 https 地址，例如 `https://panel.example.com:8443`。部署后从 GitHub 访问一次 `/health`，不通只给警告，不算失败；不填时检查 `https://<SERVER_HOST>:8443`。填 http 地址会给出明文传输的警告 |
| `DESKTOP_UPDATE_SOURCE` | 可选。客户端默认的更新源（https），不填时客户端从所连的面板取更新 |

## 失败时

- 构建失败：服务器没有任何改动。
- 升级失败：`upgrade.sh` 已经自动回滚到原来的版本，Actions 日志会显示当前运行的版本。完整日志在服务器 `/var/log/server-panel/upgrade-<时间>.log`。
- 解压后的发布包放在服务器 `/root/incoming/<版本>`，只保留最近 2 个。

## 部署通知邮件

每次部署成功后，工作流会建一个 GitHub Release（标签就是部署的版本号），内容是：

- 部署结果：版本、提交、时间、运行记录链接；
- `changelog.json` 里这个发布号（r<N>）的更新说明；
- 自上一次部署以来的全部提交（最多 100 条）。

GitHub 会把新 Release 发邮件给关注了仓库发布的人。要收到邮件：

1. 打开仓库页面，点右上角 **Watch → Custom**，勾选 **Releases**，点 Apply。
2. 在 GitHub **Settings → Notifications** 里确认 **Email** 通知已打开，邮件会发到这里设置的通知邮箱（可在 **Custom routing** 里为这个仓库单独指定）。

部署失败时没有 Release；GitHub 默认会把工作流失败的通知发给触发它的人。
