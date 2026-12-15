# 授权文件：签发与校验

面板的授权是离线的签名文件（`internal/license/signed.go`）。授权**不限制任何功能**：没有授权或授权过期时，面板按免费版运行，主机、用户数量不限（2026-12-15 决定）。授权文件只标明版本、授权对象和有效期；格式里保留了主机、用户数量上限，签发时不填就是不限。

## 格式

一行文本：

```
SPL1.<内容 JSON 的 base64url>.<Ed25519 签名的 base64url>
```

签名覆盖 `SPL1.<内容>` 这一段。内容字段：

| 字段 | 说明 |
| --- | --- |
| `v` | 格式版本，目前是 1 |
| `id` | 授权编号，签发工具生成，如 `L-20261215-8d30d791e7c68269` |
| `licensee` | 授权给谁 |
| `edition` | `personal`、`professional` 或 `enterprise` |
| `issuedAt` | 签发时间（UTC） |
| `expiresAt` | 到期时间，省略为长期有效 |
| `maxHosts` / `maxUsers` | 数量上限，省略或 0 为不限 |
| `note` | 备注，显示在授权卡片上 |

面板读取时忽略空格和换行（邮件里折行没关系），不认识的字段会被拒绝。

## 签名密钥

- 私钥：签发人电脑上的 `~/.server-panel/licence-signing.key`（2026-12-15 生成）。**只放在签发人电脑上，另外加密备份**；拿到私钥的人可以签发授权。私钥丢失后已签发的授权仍然有效，但不能再签发新的。
- 公钥：写在 `internal/license/signed.go` 的 `trustedKeys` 里，随面板发布。

换密钥：`go run ./cmd/licence keygen -key <新文件>` 生成新密钥，把新公钥**加到** `trustedKeys`（旧公钥留着，已签发的授权才能继续用），发布面板后再用新私钥签发。要作废一把泄露的密钥，从 `trustedKeys` 删掉它并发布；用它签的授权在面板上会显示「校验不通过」，面板按免费版运行。

## 签发

```
go run ./cmd/licence issue -licensee "某某公司" -edition professional -expires 2027-12-31 -out 某某公司.lic
```

- `-expires` 是最后一天（含当天，按 UTC 到当天结束）；不写就是长期有效。
- `-max-hosts`、`-max-users` 可选，不写就是不限。
- `-note` 可选。
- 不写 `-out` 时把授权内容打印出来，可以直接复制发给对方。

签发后工具会用对应公钥再校验一遍。

## 校验

```
go run ./cmd/licence verify 某某公司.lic
```

用面板内置的公钥校验，打印编号、授权对象、版本和有效期。

## 面板端

- 「设置 → 系统 → 授权」：导入（粘贴或选择 `.lic` 文件）、查看、更换、移除；仅管理员。
- 接口：`GET` / `PUT` / `DELETE /api/v8/settings/license`（`PUT` 的请求体是 `{"text": "SPL1...."}`）。
- 授权文件保存在面板设置里（键 `license.file`），随面板数据备份和迁移一起走。
- 导入和移除记入审计日志（`settings.license.install` / `settings.license.remove`）。
- 已过期的文件不能导入；导入后到期的，面板按免费版运行并在卡片上提示，到期前 30 天开始提醒。
