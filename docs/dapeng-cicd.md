# 用大鹏 CI/CD 自动测试、构建和部署面板

[大鹏 CI/CD](https://github.com/wangzhipen/Dapeng-CiCD) 装在面板所在的服务器上。推送到 `main` 后，平台按仓库里的 `.dapeng.yml` 依次做这些事：

1. 运行测试：`scripts/ci.sh go`、`go run ./cmd/v8onlygate`、`scripts/ci.sh frontend`。
2. 用 `deploy/build-release.sh` 构建发布包，版本号是 `v<x.y.z>-<提交号前 8 位>-r<N>`。
3. 发起部署到 production，等管理员在平台上批准。
4. 批准后，通过 SSH 连到本机，用发布包自带的 `deploy/upgrade.sh` 升级面板。升级前会备份，健康检查不通过会自动回滚。
5. 在平台上手动回滚时，会用面板自己的 `deploy/rollback.sh` 切回上一个版本，不恢复数据库。

下面的命令都在服务器上执行（Ubuntu 22.04 / 24.04）。要求：

- 面板已经装在 `/opt/server-panel`。
- 建议内存 4 GB 以上，空闲磁盘 15 GB 以上：一次构建约占 2 GB，平台会保留最近 20 次的发布包（每个约 80 MB）。

## 1. 安装构建工具

需要 Go 1.26 和 Node.js 24，平台构建面板时会用到。ARM 服务器把下面的 `amd64` 换成 `arm64`。

```bash
sudo apt-get update && sudo apt-get install -y git curl tar python3 make acl
curl -fsSLO https://go.dev/dl/go1.26.0.linux-amd64.tar.gz
sudo rm -rf /usr/local/go && sudo tar -C /usr/local -xzf go1.26.0.linux-amd64.tar.gz
sudo ln -sf /usr/local/go/bin/go /usr/local/go/bin/gofmt /usr/local/bin/
curl -fsSL https://deb.nodesource.com/setup_24.x | sudo -E bash - && sudo apt-get install -y nodejs
go version && node --version
```

## 2. 安装平台

```bash
git clone https://github.com/wangzhipen/Dapeng-CiCD.git && cd Dapeng-CiCD
make web build
sudo deploy/install.sh bin/dapeng
sudo -u dapeng env DAPENG_DATA_DIR=/var/lib/dapeng dapeng user add admin   # 输入两次密码
```

仓库是私有的话，`git clone` 会要用户名和密码：用户名填 GitHub 用户名，密码填一个对这个仓库有读权限的令牌。

平台只监听本机的 `127.0.0.1:8090`。在自己电脑上开一条 SSH 隧道，然后打开 <http://127.0.0.1:8090>，用 admin 登录：

```bash
ssh -L 8090:127.0.0.1:8090 <你的账号>@<服务器地址>
```

## 3. 部署账号

平台用这个账号 SSH 到本机执行升级。升级要 root 权限，所以给它免密 sudo。

```bash
sudo useradd --create-home --shell /bin/bash deploy
echo 'deploy ALL=(root) NOPASSWD: ALL' | sudo tee /etc/sudoers.d/dapeng-deploy && sudo chmod 440 /etc/sudoers.d/dapeng-deploy && sudo visudo -c
sudo -u deploy mkdir -m 700 /home/deploy/.ssh
sudo -u deploy ssh-keygen -t ed25519 -N '' -C dapeng-deploy -f /home/deploy/.ssh/id_ed25519
sudo -u deploy cp /home/deploy/.ssh/id_ed25519.pub /home/deploy/.ssh/authorized_keys
sudo cat /home/deploy/.ssh/id_ed25519   # 私钥：填到平台环境的「部署私钥」，填完再执行最后一行删掉它
ssh-keyscan -t ed25519 127.0.0.1        # 填到平台环境的「服务器主机指纹」
sudo rm /home/deploy/.ssh/id_ed25519
```

## 4. 在平台上接入 Server-Planel

1. **项目 → 新建**：
   - 项目名填 `server-planel`，仓库地址填 `https://github.com/wangzhipen/Server-Planel.git`，默认分支填 `main`。
   - 访问令牌用 GitHub 的细粒度令牌，只给这个仓库的 Contents 只读权限。
2. **项目 → 环境 → 新建**：
   - 环境名填 `production`，服务器地址 `127.0.0.1`，SSH 端口 `22`，SSH 用户 `deploy`。
   - 部署私钥和服务器主机指纹填第 3 步的输出，勾选「用 sudo 执行部署脚本」。
3. **项目 → 运行**：手动运行一次 `main`。测试和构建通过后，到「部署」页批准，看部署日志。

## 5. 推送自动触发（可选）

GitHub 的 Webhook 要能从外网访问平台，所以先按平台的 [docs/install.md](https://github.com/wangzhipen/Dapeng-CiCD/blob/main/docs/install.md) 第 3 节，用 nginx 给平台配好 HTTPS 域名。然后：

1. 在平台的项目「Webhook」页，复制地址和密钥。
2. 在 GitHub 打开 Server-Planel → Settings → Webhooks → Add webhook：
   - 填入复制的地址和密钥，Content type 选 `application/json`，只选 push 事件。

不配 Webhook 也可以，每次在平台上手动运行即可。

## 出问题时

- **部署日志**：在平台的「部署」页。
- **面板升级日志**：服务器上的 `/var/log/server-panel/upgrade-*.log`。
- **健康检查**：`curl -s http://127.0.0.1:3000/health`，在本机执行能看到面板正在运行的版本号。
- **手动回滚**：
  - 在平台上：项目 →「环境」→「查看服务器版本」，选一个版本回滚。
  - 不用平台：在服务器上执行 `sudo bash /opt/server-panel/current/deploy/rollback.sh`。
