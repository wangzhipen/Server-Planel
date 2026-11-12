# 界面组件

页面只用这里列出的组件拼装，不直接写原生的 `<input>`、`<select>`、`<button>`，也不写色值和像素字号（`npm run lint:ui` 检查）。令牌见 [ui-tokens.md](ui-tokens.md)。开发模式下打开 `/dev/components` 可以看到全部组件和它们的各种状态。

## 基础组件（`components/ui/`）

| 组件 | 用途 |
|---|---|
| `Button` | 按钮：`default`、`outline`、`secondary`、`ghost`、`destructive`、`link`；尺寸含 `inline`（文字里的按钮）；`loading`、`disabledReason` |
| `PlainButton` | 不带外观的按钮，给就地定样式的行、标签、卡片用；默认 `type="button"`，有键盘焦点环。操作按钮用 `Button` |
| `Input`、`Textarea`、`Select`、`Checkbox`、`Radio`、`Slider`、`ColorInput` | 原生控件加统一外观，键盘和读屏行为不变；`Input`、`Select` 默认占满一行，要原生宽度加 `w-auto` |
| `Switch` | 立即生效的开关 |
| `RadioGroup` | 少量选项全部摆出来让用户选一个；方向键移动。选项要摆在表格行或卡片里时用单个 `Radio` |
| `NavTabs`、`NavTab`、`TileButton`、`Segmented` | 模块页签、入口卡片、视图或时间范围切换 |
| `Combobox` | 从很多选项里挑一个，可以输入筛选；`allowCustom` 允许输入列表外的值 |
| `Field` | 标签、提示、错误和控件绑在一起，不用手写 id |
| `Form`、`FormActions` | 提交时按钮转圈并禁用，失败时在按钮上方显示错误；主按钮在最右 |
| `DateRangePicker` | 开始和结束时间，带「最近 1 小时 / 24 小时 / 7 天 / 30 天」 |
| `Stepper` | 向导的步骤条 |
| `Tooltip` | 悬停或键盘聚焦时的简短说明；必须看到才能完成任务的内容不要放这里 |
| `DropdownMenu` | 「更多操作」菜单；方向键、首字母、Esc |
| `Alert` | 页面内提示：`info`、`success`、`warning`、`destructive` |
| `Skeleton`、`SkeletonCard`、`SkeletonRows` | 加载中的占位 |
| `LoadingState`、`EmptyState`、`QueryState` | 一次查询的加载、出错、为空三种情况，按这个顺序 |
| `Dialog`、`Drawer`、`Popover`、`Tabs`、`Badge`、`Card`、`Progress`、`Pager` | 与原来相同 |

## 业务组件（`components/`）

接口在阶段三定型，迁移页面时只加可选参数，不改已有参数。

### `DataTable`

列表页都用它。参数：

- `id`：在浏览器里记住隐藏的列、列宽、排序和每页条数。
- `columns`：每列给 `cell`。给了 `value` 就能排序、搜索、导出；`required` 的列不能隐藏。
- `filters`：选择型筛选，例如「全部状态」。不给 `options` 时从数据里取值；每个选项后面显示选中后会剩几条。
- `searchable`：搜索所有列，或用 `searchText` 指定搜索内容。
- `bulkActions`：勾选行后出现批量操作栏。
- `exportName`：导出当前筛选结果为 CSV。
- `onRowClick`、`activeKey`：点击一行打开详情抽屉，并高亮这一行。
- `paged={false}`：不分页。超过 200 行时只绘制可见的行（虚拟滚动），行高由 `rowHeight` 指定，行内不能换行。
- 加载、出错、为空：交给 `loading`、`error`、`onRetry`、`emptyTitle`、`emptyHint`、`emptyAction` 参数。

### `DetailDrawer`、`DetailFields`

从右侧滑出一行的详情，列表保持原位。标题区放名称、状态和操作，详细信息分标签页。`DetailFields` 是概览页的「名称 / 值」网格。

### `useConfirm`

所有确认都用它，不用 `window.confirm`。

```tsx
const [confirm, confirmDialog] = useConfirm();
if (!(await confirm(tx("删除站点 {name}？", "Delete site {name}?", { name }), {
  requireText: name,                 // 高危：必须输入对象名
  consequences: [tx("网站文件和配置会被删除", "The site's files and configuration are deleted")],
}))) return;
```

- `destructive`：确认按钮变红，用于删除或停止。
- `requireText`：高危操作，必须输入这段文字（通常是对象名）才能确认，同时按钮变红。删除主机、数据库、站点、集群、虚拟机等不能撤销的操作都要加。
- `consequences`：逐条列出会发生什么。

### `Wizard`

多步表单，例如建站、建库。每步可以给 `validate`，点「下一步」时检查，不通过就说明原因并停在这一步。`optional` 的步骤可以跳过。完成过的步骤可以从步骤条点回去。`onFinish` 抛出错误时显示错误，已填的内容保留。

## 页面外壳（`components/page-shell.tsx`）

每个页面按同一个结构摆放：

1. **标题栏**：页面名称由外壳显示，页面里不再重复写大标题。页面的操作用 `PageActions` 放进标题栏：刷新、导出等次要操作在前，页面唯一的主操作（「新建站点」「接入主机」）用 `primary` 传入，固定在最右。
2. **主机**：当前主机在顶栏的主机选择器里，页面不再各放一个。
3. **筛选条**：列表的筛选用 `FilterBar`，放在列表正上方：选择和时间范围在前，搜索框占剩余宽度，开关类放 `end`。宽屏上滚动列表时它停在标题栏下面。视图或时间范围切换用 `Segmented`。
4. **内容**：`DataTable` 或卡片。

试点页面：审计日志（筛选条、标题栏操作）、告警中心（视图切换、标题栏操作，去掉页内重复的标题）。阶段三的各批迁移按这个结构改。

开发时不连后端也能查看组件：`cd frontend && npx vite`，打开 `/tests/browser/ui-gallery.html`。

## 规则（`scripts/ui-lint.mjs`）

页面里不写原生 `<input>`、`<select>`、`<button>`，不写 `text-[11px]` 这类任意字号，不写十六进制颜色，不用 `window.confirm`。2026-11-12 起例外清单为空，新代码一律按规则写。十六进制颜色只出现在四个文件：`lib/preferences.ts`（配色主题）、`lib/terminal-prefs.ts`（终端配色）、`lib/os-brands.ts`（系统品牌色）、`lib/color-values.ts`（作为数据的颜色和导出文件用的纸面颜色）。


## 文案（`scripts/i18n-catalog.mjs`）

新文案写进字典（`src/i18n/zh-CN.ts`、`en-US.ts`），页面里用 `t("key")` 读。现有的行内 `tx("中文", "English")` 和 `localize(...)` 全部被脚本抽到 `src/i18n/catalog.json`：每条中文、它的英文、用在哪些文件，以及同一句中文在不同地方英文不一致的清单（`differing`），审校文案看这一个文件即可。改文案仍在使用处改，然后运行 `node scripts/i18n-catalog.mjs` 重新生成。CI 检查目录是最新的，并且行内调用的数量只能减少（`scripts/i18n-baseline.json`）。目录不被应用加载：把全部页面的文案放进字典会进主包，超出首屏预算。
