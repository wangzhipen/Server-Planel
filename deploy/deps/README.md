# 第三方依赖的容器化部署

面板本体是静态编译的 Go 程序，不依赖系统库。真正和 Linux 发行版绑定的只有三个第三方组件：

| 组件 | 用途 | 容器镜像（已固定版本） |
|---|---|---|
| PostgreSQL | 面板业务数据 | `postgres:16.16-alpine` |
| guacd | 浏览器远程桌面（RDP/VNC） | `guacamole/guacd:1.5.5`（内置 FreeRDP 2，官方测试组合） |
| Prometheus | 监控历史 | `prom/prometheus:v2.53.2` |

如果用各发行版自带的包来装，版本和编译选项各不相同。例如 OpenCloudOS 9 的 guacd 1.5.4 链接 FreeRDP 3.31，一连接 RDP 就崩溃；CentOS 7 的 PostgreSQL 客户端只有 9.2。每换一种服务器都要重新排查一遍。

改为容器运行后，**宿主机只需要 Docker 这一个依赖**，其他组件在任何发行版上的版本和行为都完全一致。

## 新服务器（一条命令）

```bash
bash deploy/deps/setup.sh --write-env
bash deploy/install.sh        # 之后照常安装面板
```

`setup.sh` 会依次完成以下工作：

1. 检查 Docker 和 compose 插件，缺少时用系统包管理器安装（apt / dnf / yum / zypper / apk 都支持）。
2. 启动三个容器，全部只监听 `127.0.0.1`，地址和原来一样（5432 / 4822 / 9090）。
3. 生成数据库密码，保存在 `/etc/server-panel-deps.env`（权限 600），重复运行不会变。
4. 安装容器版的 `pg_dump / pg_restore / psql`。`upgrade.sh` 升级前的数据库备份和失败回滚会自动使用它们，宿主机不需要安装 PostgreSQL 客户端。
5. 带 `--write-env` 时，把 `PANEL_DATABASE_URL`、`PANEL_GUACD_ADDR`、`PANEL_PROMETHEUS_URL` 写入 `/etc/server-panel.env`。已存在的值不会被覆盖。

## 已有服务器

脚本会检测端口：如果某个组件已经由系统服务提供，就跳过它并给出提示，不会抢占端口。也可以按需只替换其中一部分，例如只把出问题的 guacd 换成容器：

```bash
systemctl disable --now guacd          # 停掉系统自带的 guacd
bash deploy/deps/setup.sh --skip postgres,prometheus
```

已有数据库的迁移（可选）：先用 `pg_dump` 导出，导入到容器版数据库，再修改 `PANEL_DATABASE_URL`。不迁移也可以继续使用原来的数据库。

## 日常运维

```bash
cd /opt/server-panel/deps
docker compose --env-file /etc/server-panel-deps.env ps        # 查看状态
docker compose --env-file /etc/server-panel-deps.env logs guacd
docker compose --env-file /etc/server-panel-deps.env pull && \
  docker compose --env-file /etc/server-panel-deps.env up -d   # 升级（先改 docker-compose.yml 里的版本号）
```

数据保存在 Docker 卷 `server-panel-deps_pgdata` 和 `server-panel-deps_promdata` 中。删除容器不会丢失数据。

## 为什么用 host 网络

guacd 需要访问 RDP 目标机器，以及面板在本机开的隧道端口；Prometheus 需要抓取 `127.0.0.1:3000` 上的面板指标。使用 host 网络后，这些地址都和原来一样，面板配置不用改。三个服务都显式绑定在 `127.0.0.1`，不会暴露到公网。

## 备选方案

如果服务器上不能装 Docker，可以在每次发布时由 CI 为常见发行版打包静态依赖（例如预编译的 guacd + FreeRDP 2 放进 `/opt/server-panel/runtime`）。这样能做到离线安装，但需要维护的构建矩阵更大。对个人面板来说，Docker 方案维护成本最低，因此作为推荐方案。
