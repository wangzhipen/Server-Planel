# 界面令牌

所有颜色、字号和间距都定义在 `frontend/src/styles/index.css` 的 `:root`（浅色）和 `.dark`（深色）里，Tailwind 通过 `frontend/tailwind.config.ts` 引用。新代码只用下面的名字，不写具体的色值或像素。

## 颜色

| 用途 | 令牌 | Tailwind |
|---|---|---|
| 页面底色、正文 | `--background`、`--foreground` | `bg-background`、`text-foreground` |
| 卡片 | `--card`、`--card-foreground` | `bg-card` |
| 主色（鼠尾草绿） | `--primary`、`--primary-foreground` | `bg-primary`、`text-primary` |
| 次要文字、浅底 | `--muted`、`--muted-foreground` | `text-muted-foreground`、`bg-muted` |
| 选中、高亮底 | `--accent`、`--accent-foreground` | `bg-accent` |
| 边框、输入框边、焦点环 | `--border`、`--input`、`--ring` | `border`、`ring` |
| 状态：成功、警告、危险、提示 | `--success`、`--warning`、`--destructive`、`--info` | `text-success`、`bg-warning/10` … |
| 导航栏 | `--rail`、`--rail-2`、`--rail-foreground` | `bg-rail` |
| 日志和控制台（两种主题都是深色） | `--code-bg`、`--code-fg`、`--code-muted`、`--code-error` | `bg-code`、`text-code-foreground`、`text-code-muted`、`text-code-error` |

状态色只表达状态：绿色是正常，琥珀色是要注意，红色是出错或危险操作。

## 图表

从 `@/lib/chart-colors` 取，不在页面里写色值。

| 函数或常量 | 用途 |
|---|---|
| `seriesColor(i)` | 没有固定含义的系列（每台主机、每个 Pod、每个模型一条线），8 种颜色循环，对应 `--series-1` … `--series-8` |
| `metricColor.cpu` / `memory` / `iowait` / `diskRead` / `diskWrite` / `netRx` / `netTx` / `load` | 主机指标：同一个指标在所有图上颜色相同，对应 `--chart-*` |
| `toneColor.ok` / `warn` / `danger` | 仪表盘和进度条的正常、警告、严重，对应 `--tone-*` |
| `resolveToken(name)` | 画布绘制、导出图片等不认识 `var()` 的地方，取令牌的实际值 |

## 字号

六档，单位是 rem，所以「设置 → 外观 → 文字大小」会一起缩放。

| Tailwind | 令牌 | 默认大小 | 用在 |
|---|---|---|---|
| `text-micro` | `--text-micro` | 11 px | 密集表格里的徽标、计数、图例 |
| `text-caption` | `--text-caption` | 12 px | 表格辅助信息、徽标、时间 |
| `text-body-sm` | `--text-body-sm` | 13 px | 表格正文、紧凑列表 |
| `text-body` | `--text-body` | 14 px | 正文、表单 |
| `text-title` | `--text-title` | 16 px | 卡片标题 |
| `text-heading` | `--text-heading` | 20 px | 页面标题 |

现有页面里的 `text-xs`（12）、`text-sm`（14）、`text-base`（16）、`text-xl`（20）与上表一致，可以继续用；13 px 只能用 `text-body-sm`，不要写 `text-[13px]`；10–11 px 用 `text-micro`。

`cn()` 知道这几个名字是字号（`lib/utils.ts`），所以 `text-caption text-muted-foreground` 两个都保留。

## 间距

| 令牌 | 值 |
|---|---|
| `--space-1` … `--space-8` | 4、8、12、16、20、24、32 px（4 px 一档） |

随密度变化的三个布局间距：

| Tailwind | 令牌 | 紧凑 | 舒适（默认） | 宽松 |
|---|---|---|---|---|
| `gap-page`、`space-y-page` | `--page-gap` | 16 px | 24 px | 32 px |
| `p-card` | `--card-pad` | 12 px | 16 px | 20 px |
| `h-control` | `--control-h` | 36 px | 40 px | 44 px |

密度在「设置 → 外观 → 界面密度」里选，根元素加 `density-compact` 或 `density-spacious`。新组件用上面三个间距，就会自动跟随密度；老页面里的 `p-4`、`gap-4`、`gap-6`、`space-y-4`、`space-y-6`、`h-10`、`py-2` 也会按密度调整。

## 圆角和阴影

| Tailwind | 令牌 |
|---|---|
| `rounded-sm` / `rounded-md` / `rounded-lg` | 由 `--radius` 推出，配色只能让圆角更圆，不能变成直角 |
| `shadow-elev1` / `shadow-elev2` / `shadow-elev3` | `--elev-1` … `--elev-3`：贴面、卡片、弹出层 |
