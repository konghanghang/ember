# Ember 前端设计规范

本规范用于统一 Ember（Vue 3 + Tailwind + Element Plus）的视觉与交互，优先解决“跨页面一致性”和“可维护性”。

## 1. 核心原则

- 一致性优先：同类页面必须共享同一布局骨架、按钮语义、输入反馈。
- 信息分层：标题区、筛选区、数据区分层，不混杂。
- 实用主义：避免重复操作与装饰性复杂度，优先可读、可扫、可点。

---

## 2. 视觉基线

### 2.1 色彩

- 品牌主色：`ember`（丝绒红 `#B3141D`，与首页放映厅座椅一致），用于主按钮、选中态和焦点强调；焦点光圈用 `rgba(179, 20, 29, 0.1)`。
- 中性色：Tailwind 的 `gray` / `slate` 在 `tailwind.config.js` 中统一覆盖为暖灰色板（50–900 与默认 gray 明度逐级对应），页面里照常写 `text-gray-500`、`bg-gray-50` 即可，不再手写冷灰十六进制值；确需写死颜色时使用暖灰色板中的对应值。
- 页面底色：控制台主区域 `bg-cinema-bg`（暖白 `#F7F3F0`，与首页一致）；`bg-gray-50` 用于页内浅底区块。
- Element Plus 主色及其深浅变体在 `base.css` 中统一覆盖，组件内不要再单独指定主色；默认 `el-tag--primary` 单独保持浅天蓝信息语义，避免随品牌红误读为危险态。
- 内容容器：`bg-white`。
- 状态色：成功绿、警告黄、错误红、信息蓝。

### 2.2 字体与文本

- 字体：以 system-ui 系统字体栈为基线（代码文本使用系统等宽字体），不引入自托管 Web Font；确需新增字体声明时必须先修订本条并说明原因。
- 页面标题：`text-2xl font-bold text-gray-900`。
- 说明文案：`text-sm text-gray-500/600`。

### 2.2.1 文案克制规则

- 面向用户的页面默认先做减法，不预设“解释型文案”是必需品。
- 标题下的补充说明、统计卡下的解释句、入口卡里的指导性描述，默认不写；只有在缺少这句会让用户无法判断下一步、容易误操作或无法理解当前状态时，才允许补一句。
- 允许保留的文案类型：
  - 状态确认：例如“当前可用”“服务器访问已锁定”
  - 关键约束：例如“控制台与 Emby 客户端共用同一套账号密码”
  - 风险提示：例如过期、不可用、不可逆操作说明
- 不允许默认出现的文案类型：
  - 设计者视角的解释：如“快速查看当前片库规模”
  - 功能介绍式废话：如“需要搜索、浏览或播放内容时，从这里直接进入”
  - 对数字或入口做二次翻译：如“电影条目总量，适合快速判断片库体量”
- 必须补说明时，遵守下面的收口规则：
  - 一块区域最多一条补充说明
  - 单句优先，不写两句连续解释
  - 只说明用户决策真正需要的信息，不解释页面设计意图
  - 能通过标题、标签、按钮文案表达清楚的，不再额外补句子
- 控制台、概览页、设置页、列表页默认按“少说明、强标题、清动作”处理；不要把页面写成操作说明书。

### 2.3 尺寸常量（推荐）

- 输入高度：`42px`
- 圆角：卡片 `rounded-2xl`，输入/按钮 `rounded-xl`
- 边框：`border-gray-100/200`
- 焦点光圈：`ring-4` + `ember/10`

---

## 3. 基础组件规范

### 3.1 卡片（Card）

```html
<div class="bg-white rounded-2xl border border-gray-100 shadow-sm overflow-hidden"></div>
```

- 不使用厚重边框；通过留白和层级区分信息。
- 操作卡片默认使用白底容器（`bg-white` + `border-gray-100`），通过标题、标签、按钮和局部强调色表达重点。
- 非状态型信息区不要使用大面积深色整卡（如整块黑底）作为默认强调方式，避免同一页面出现第二套视觉语义。

### 3.2 按钮（Button）

- 主操作：`.btn-ember`
- 次操作：白底描边（`bg-white border border-gray-200`）
- 同一页面的主操作按钮语义必须统一，默认全部使用品牌主色体系（`ember`）。
- 禁止在同一页面同时混用“品牌主按钮”和无明确语义来源的黑色主按钮。
- 若一个区块存在“主操作 + 次操作”，主操作使用 `.btn-ember`，次操作使用白底描边，不反转语义。
- 页面级主 CTA、表单提交、确认保存优先使用 `.btn-ember`。
- 图标操作按钮、筛选区重置按钮、返回按钮等局部动作使用 Tailwind 内联样式，不强行套 `.btn-ember`。
- 深色或高强调背景中的反色按钮属于局部特例，可以保留白底样式，但不能扩散成通用主按钮基线。
- 图标按钮必须有 `aria-label`
- 可点击元素必须有 `cursor-pointer`
- 危险操作按钮统一使用浅底/描边一族（如 `bg-red-50 text-red-600 border border-red-200`，或 Element Plus `danger` + `plain`）；实心 `bg-red-600` 只保留给不可逆操作的最终确认按钮，同一页面不得出现三种以上危险按钮深浅。

### 3.3 输入（Input）

- 默认：浅灰底 + 细边框
- Focus：白底 + 品牌色边框/光圈
- 输入框不得仅靠 placeholder 传递语义，必须有可见 label（筛选区强制）
- 基于 Element Plus 的输入框，边框、圆角、焦点光圈统一落在 `.el-input__wrapper` 层，不要再给内部 `input` 元素额外添加边框或阴影，避免出现双层输入框。
- `input-ember` 这类输入样式类，只负责统一外层容器表现；内部 `input` 应保持透明、无边框、无额外阴影。
- 表单型字段已形成稳定全局基线：
  - 文本输入：`input-ember`
  - 普通下拉：`form-select`
  - 日期输入：`form-date`
  - 数字输入：`form-number`
- 同类字段样式一旦进入全局基线，不再允许在页面内重复覆盖同一套 `el-select__wrapper`、`el-date-editor`、`el-input-number` 外观。
- 单值日期 / 周选择器的 `form-date` 宽度必须跟随容器；共享规则需高于 Element Plus 异步样式的 `.el-date-editor.el-input`，避免默认 220px 宽度覆盖窄容器并与相邻按钮重叠。

### 3.4 Ember 基础组件使用规则

当前后台与控制台高频页面，默认优先使用 `services/web/src/components/ember/` 下的基础组件，而不是在 view 内重新拼一套骨架。

- `EmberPageHeaderCard`
  - 用于页面标题、说明、统计 badge、右侧操作区。
  - 后台列表页、中心页、带管理动作的摘要页默认优先使用。
  - 中心页必须由容器统一承载唯一页头和分段导航；嵌入子页使用 `hideTitle` 收起重复标题与说明，但统计 badge、操作区和主体内容必须保留。
  - 若页面只是局部嵌入块、没有完整页头语义，可以不强行套。
- `EmberFilterPanel`
  - 用于后台列表页筛选区容器。
  - 当页面存在“筛选字段 + 查询/重置按钮”时，默认必须使用，不再在 view 内手写一层灰底卡片。
  - 纯单按钮工具条、纯 tabs 工具条不使用它。
- `EmberTableCard`
  - 用于表格容器、统一表头样式和分页区。
  - 页头或上下文已表达同一语义时，允许主表不设标题，不为补标题而制造重复文案；同页存在多张表、或表格语义与页头不一致时，必须通过 header slot 或等价标题语义补回区块标题。
  - 后台列表页默认必须使用，避免每页重复写 `overflow-hidden + rounded-2xl + header-cell-style`。
  - 没有表格主体的卡片型页面不应硬套。
- `EmberSearchInput`
  - 用于关键词、用户名、ID、兑换码这类搜索输入。
  - 带左侧 icon 的后台筛选输入默认优先使用，不再复制 `group + absolute icon + filter-input` 写法。
  - 外观应消费全局 field token，不在组件内部再写第二套高度、圆角、focus ring 常量。
- `EmberSelectField`
  - 用于后台筛选下拉字段。
  - 如果只是表单内部普通 `select`，仍可保留 `form-select` 一类局部样式；不要把筛选字段和表单字段混成同一套职责。
  - 外观应消费全局 field token，不在组件内部再写第二套高度、圆角、focus ring 常量。
- `EmberDateField` / `EmberDateRangeField`
  - 用于后台筛选日期字段。
  - 自定义左侧图标时必须隐藏组件内置前缀图标，避免双图标。
  - 单日期与日期范围必须按各自组件使用，不要在页面里再单独复制一套日期框样式。
  - 外观应消费全局 field token，不在组件内部再写第二套高度、圆角、focus ring 常量。
- `EmberFormDialog`
  - 用于通用新建/编辑弹窗。
  - 需要统一 header / body / footer 节奏的后台表单，默认优先使用。
  - 若弹窗内部结构高度定制、已明显超出通用表单容器边界，可以保留页面内实现，但必须说明原因。
- `EmberSegmentTabs`
  - 用于计费中心、兑换中心这类页内单选分段切换或模式切换。
  - 当前实现基于 `radiogroup / radio` 单选语义，不默认承诺 `tabpanel` 关系；需要真实 tabs 时，页面层必须额外补齐 panel 绑定。
  - 组件内建 roving tabindex、左右方向键和 `Home / End` 快捷键，不再手写第二套按钮组键盘交互。
  - 每个调用点必须提供有业务语义的 `aria-label`，禁止继续依赖泛化默认文案。
  - 分段超出容器宽度时组件内部横向滚动（隐藏滚动条）并把选中项滚入可视区，调用方不要再外包 `overflow-x-auto`。
  - 默认 `fullWidth` 只在 `lg` 以下撑满；需要所有断点都撑满并均分（如侧边栏分区切换）时使用 `stretch`。
  - 与日期 / 下拉等筛选字段并排时必须开启 `fieldHeight`（与字段同为 42px），上方补同款字段标签，并用底部对齐（`items-end`），避免分段条与输入框高低错位。
- `EmberMetricCard`
  - 用于简单统计卡或单值摘要卡：标题、主值、补充说明三段式。
  - 主值既可以是数字，也可以是时间、日期或短文本摘要；只要仍属于单值展示，就应优先复用。
  - 若卡片内部有复杂图标区、双列信息区、状态组合，不要为了“统一”硬套，允许保留局部特例。
- `EmberEmptyStateCard`
  - 用于统一空状态容器，支持中性态、风险态和可选动作按钮。
  - 高重复场景默认优先使用，不再在页面里反复手写 dashed empty state 容器。

### 3.5 Tone Token 与时间格式

- `services/web/src/components/ember/tokens.ts` 是当前前端 tone token 单一来源。
- 当前统一 tone 仅允许：`neutral`、`info`、`success`、`warning`、`danger`。
- 页面层与基础组件都不再自造第二套 tone 命名；像 `ink`、`ready`、`today` 这类页面内历史命名，必须先映射回这 5 个值再落到组件契约。
- `EmberEmptyStateCard`、`EmberMetricCard` 等基础组件如果暴露 tone/状态语义，必须复用这套 token。
- 时间展示统一通过 `services/web/src/utils/date.ts` 输出，不再在 view 内直接写 `Date#toLocaleString()` / `Date#toLocaleDateString()`。
- 当前日期工具基线：
  - `formatDateTime(value, 'short' | 'long' | 'date' | 'time' | 'relative')`
  - `formatDate(value)` 兼容旧调用，等价于 `formatDateTime(value, 'short')`
  - `formatDateOnly(value)` / `formatTimeOnly(value)` 用于拆分日期与时间展示

特例边界：

- `TVCalendarView`、首页重视觉模块、强业务编排页面，允许先保留页面内实现。
- 首页按“放映厅”组织：首屏是银幕 + 放映厅 + 入口三段。银幕承载标题“你的私人放映厅”与一句说明，背景是抽象海报墙（只有色块与几何图形，不展示真实片源）慢推镜头；下方四排红色座椅，观众从两侧沿过道走入前排入座，坐满后停留再清场循环；入口是“注册 / 登录”两个按钮加一行跟随注册模式的说明（模式未知时不显示）。银幕与座位联动：有人坐下时点亮一张海报，前排越满银幕越亮。页面底色为浅暖白，品牌红只出现在座椅与 logo。首页只负责引导，不承担兑换码输入或校验；开启“减少动态效果”时停止推镜头、海报点亮与行人，前排固定显示部分观众。
- 允许特例，不允许偷懒；凡是高频后台骨架重复场景，不再接受“直接在 view 里重新写一套”。

---

## 4. 列表页标准骨架（必须）

管理后台列表页统一采用两段结构：

1. `Header Card`：页面标题 + 统计 + 筛选工具条  
2. `Table Card`：表格 + 分页条

实现约束：

- `Header Card` 默认使用 `EmberPageHeaderCard`
- 筛选区默认使用 `EmberFilterPanel`
- `Table Card` 默认使用 `EmberTableCard`
- 页内分段中心页若存在 tabs，优先在 `Header Card` 的 actions/tabs 区挂接 `EmberSegmentTabs`

示例骨架：

```html
<div class="space-y-6">
  <div class="bg-white p-6 rounded-2xl border border-gray-100 shadow-sm">...</div>
  <div class="bg-white rounded-2xl border border-gray-100 shadow-sm overflow-hidden">...</div>
</div>
```

---

## 5. 搜索与筛选规范（重点）

### 5.1 搜索输入模式

- 统一使用 `group-focus-within` 驱动 icon 与输入焦点态。
- icon 必须 `pointer-events-none`，避免遮挡点击。
- 必须提供 `aria-label`。
- 搜索框是页面级交互入口，保持自定义 Tailwind 写法，不要强行统一为 `.input-ember`。
- 日期类筛选控件也按同一视觉基线处理：`42px` 高度、`rounded-xl` 圆角、默认浅灰底 + inset 细边框、focus 时使用 `ember` 边框和光圈。
- 单日期选择器使用紧凑宽度，宽度只覆盖 `YYYY-MM-DD` 这类单值展示，不要做成接近日期范围选择器的长度。
- 日期范围选择器必须比单日期更宽，并完整展示开始/结束日期；不要把单日期和日期范围混用同一宽度。
- 自定义日期图标时，禁止和组件内置图标并存，避免出现双图标或重复占位。

### 5.2 筛选工具条模式

适用于用户管理、兑换历史、支付记录等列表页。

- 标题在上，筛选卡片在下，禁止左右并排导致大面积空白。
- 筛选卡片默认一层：筛选字段 + 操作按钮（查询/重置）。
- “已生效筛选标签”是可选增强，不是默认要求。
- 筛选按钮组统一右对齐：
  - 桌面端右对齐
  - 移动端换行后也保持按钮组靠右
  - 顺序固定：左 `重置`，右 `查询`
- 若存在“查询”，筛选操作区默认不再放“刷新”（避免重复语义）。
- 多数据区页面如果“查询”只筛选其中一张列表，而统计、日志或辅助面板会独立变化，可以在 `Header Card` actions 提供页面级“刷新”：必须一次刷新全部数据区、保留当前筛选，并提供 loading/disabled 反馈；禁止把该动作塞回筛选按钮组。

### 5.3 条件数量分级

- `1` 个条件：紧凑模式（字段固定宽度 + 右侧按钮）
- `2~4` 个条件：网格模式（`grid-cols-1 md:grid-cols-2 2xl:grid-cols-4`）
- `5~8` 个条件：主区保留高频，其他放“更多筛选（折叠）”；折叠区至少收纳 `2` 个低频字段才值得折叠，只多出 `1` 个字段时直接平铺（`5` 个条件用 `md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-5`）
- 折叠入口必须是与“重置”同款的按钮（带展开箭头与中性色数量徽标），放在操作区；禁止使用浏览器原生 `<details>` / `<summary>` 折叠三角，已生效数量不要用品牌红
- `>8` 个条件：使用“高级筛选抽屉/弹层”

### 5.4 已生效筛选反馈（可选）

- 默认不展示该区块，避免筛选区视觉噪音。
- 当筛选条件较多、用户容易忘记当前条件时，可开启该反馈。
- 若开启，建议支持“清空单项”和“重置全部”。

### 5.5 可复制模板（Vue + Tailwind）

用于后台列表页筛选区的标准实现。默认按钮右对齐，兼容单条件和多条件扩展。

```vue
<template>
  <div class="mt-4 rounded-2xl border border-gray-200 bg-gray-50/60 p-3 md:p-4">
    <div class="flex flex-col xl:flex-row xl:items-end gap-3">
      <!-- 字段区：单条件时可用 lg:max-w-md，2~4 条件用 grid-cols-2/4 -->
      <div class="grid grid-cols-1 md:grid-cols-2 2xl:grid-cols-4 gap-3 flex-1">
        <div class="space-y-1.5">
          <label class="text-xs font-semibold tracking-wide text-gray-500">关键词</label>
          <div class="relative w-full group">
            <div class="absolute inset-y-0 left-0 pl-3 flex items-center pointer-events-none">
              <el-icon class="text-gray-400 group-focus-within:text-ember transition-colors"><Search /></el-icon>
            </div>
            <input
              v-model="filters.keyword"
              type="search"
              inputmode="search"
              autocomplete="off"
              aria-label="按关键词筛选"
              placeholder="输入关键词"
              class="filter-input w-full pl-10 pr-4"
              @keyup.enter="handleSearch"
            />
          </div>
        </div>

        <div class="space-y-1.5">
          <label class="text-xs font-semibold tracking-wide text-gray-500">到期晚于</label>
          <div class="relative w-full group">
            <div class="absolute inset-y-0 left-0 pl-3 flex items-center pointer-events-none z-10">
              <el-icon class="text-gray-400 group-focus-within:text-ember transition-colors"><Calendar /></el-icon>
            </div>
            <el-date-picker
              v-model="filters.expiresAfter"
              type="date"
              value-format="YYYY-MM-DD"
              placeholder="选择日期"
              clearable
              class="w-full filter-date"
              @change="handleSearch"
            />
          </div>
        </div>
      </div>

      <!-- 按钮区：统一右对齐 -->
      <div class="flex items-center gap-2 self-end xl:ml-auto xl:shrink-0">
        <button
          @click="handleReset"
          class="px-4 py-2.5 text-sm text-gray-700 bg-white border border-gray-200 hover:bg-gray-100 rounded-xl transition-colors cursor-pointer"
        >
          重置
        </button>
        <button
          @click="handleSearch"
          class="btn-ember px-4 py-2.5 text-sm rounded-xl font-semibold shadow-sm hover:shadow-md active:scale-[0.99] cursor-pointer inline-flex items-center gap-1.5"
        >
          <el-icon><Search /></el-icon>
          查询
        </button>
      </div>
    </div>

  </div>
</template>

<style scoped>
.filter-input {
  background-color: #f9fafb;
  border: 1px solid #e5e7eb;
  border-radius: 0.75rem;
  height: 42px;
  line-height: 1.2;
  font-size: 0.875rem;
  color: #111827;
  outline: none;
  transition: all 0.2s ease;
}

.filter-input::placeholder {
  color: #9ca3af;
}

.filter-input:hover {
  background-color: #ffffff;
}

.filter-input:focus {
  background-color: #ffffff;
  border-color: var(--ember-red);
  box-shadow: 0 0 0 4px rgba(179, 20, 29, 0.1);
}

:deep(.filter-date .el-input__wrapper) {
  height: 42px;
  min-height: 42px;
  background-color: #f9fafb !important;
  border-radius: 0.75rem;
  box-shadow: 0 0 0 1px #e5e7eb inset !important;
  transition: all 0.2s ease;
}

:deep(.filter-date .el-input__wrapper.is-focus) {
  background-color: #ffffff !important;
  box-shadow:
    0 0 0 1px var(--ember-red) inset,
    0 0 0 4px rgba(179, 20, 29, 0.1) !important;
}

:deep(.filter-date .el-input__inner) {
  height: 100%;
  padding-left: 2.5rem;
  font-size: 0.875rem;
}
</style>
```

模板使用说明：

- `1` 个条件：将字段区容器改为 `w-full lg:max-w-md`，避免大面积空白。
- 若已有“查询”，不要再放“刷新”按钮。
- 新增条件优先追加到字段区，不先加按钮。
- “已生效筛选”默认关闭，仅在复杂筛选场景按需开启。
- 单日期选择器优先用于“某一天 / 某一周 / 某一月”的单值查询；日期范围选择器只用于真正需要开始时间和结束时间的场景。
- 单日期和日期范围都必须与普通输入框保持同样的圆角、边框阴影和高度，不允许因为组件默认样式而出现直角、双层边框或尺寸漂移。

---

## 6. 表格与分页规范

- 表头：`bg-gray-50` + 中灰文本 + 中等字重；后台表格统一通过 `.ember-table-card` 保持紧凑行高（`padding: 10px 0`）与柔和暖灰分割线（`#f3eeeb`）。
- 表格容器：`overflow-hidden`，避免边角溢出。
- 分页条：底部独立区域，`border-t border-gray-100 bg-gray-50/50 px-4 py-3.5 sm:px-5 sm:py-4`，窄屏允许自动折行。
- 推荐分页布局：`total, sizes, prev, pager, next, jumper`。

---

## 7. 导航与侧边栏规范

- 控制台导航数据只有一个来源：`services/web/src/constants/consoleNavigation.ts`。侧边栏、顶栏面包屑、`Ctrl / ⌘ + K` 快速跳转都从这里读取，新增或调整页面入口只改这一处，不在组件里再写第二份菜单。
- 导航分为“我的”（所有登录用户）和“管理”（仅管理员）两个分区；分区内用组标题（如“运营 / 媒体 / 系统”）分组，组标题只用于真实分类，不做装饰。
- 管理员在侧边栏顶部用 `EmberSegmentTabs`（`stretch`）切换分区；当前分区默认跟随路由，手动切换只改变展示，不触发跳转。普通用户不显示分区切换。
- 当前页高亮按最长路径前缀匹配：详情页（如 `/console/playback/users/:id`）高亮父级条目，同一时刻只高亮一项。
- 顶栏标题上方显示面包屑“分区 › 父级页面”；当前页本身是导航条目时只显示分区。
- 快速跳转候选 = 当前身份可见的导航条目 + 中心页子 tab（`consoleShortcuts`）；普通用户不得出现后台入口。
- 品牌标识统一使用 `components/common/BrandMark.vue`，首页与控制台不再各画一套 logo。
- 桌面端控制台导航采用固定侧边栏：`w-64`、白底、右边框。
- 移动端导航采用抽屉覆盖层，在 `lg` 以下显示遮罩与侧滑面板，不做第二套独立导航结构；抽屉打开时焦点移到关闭按钮，`Esc` 或点击遮罩关闭，关闭后焦点回到菜单按钮。
- 控制台页面切换动画只用约 100ms 的淡入淡出；`out-in` 模式下离开与进入串行，不允许再使用位移或更长时长拖慢后台切换。
- 导航项统一使用 `px-3 py-2.5 rounded-lg`，默认态为 `text-gray-600 hover:bg-gray-50 hover:text-gray-900`。
- 激活态统一使用 `bg-ember/10 text-ember font-semibold`，并设置 `aria-current="page"`，允许保留左侧红色指示条作为辅助强调。
- 所有导航 `router-link`、菜单开关按钮、关闭按钮都必须显式带 `cursor-pointer`。
- 图标无文字时必须提供 `aria-label`；带可见标题的导航项可不重复补 `aria-label`。

## 8. 对话框、徽章与空状态

### 8.1 对话框

- 常用宽度基线：
  - 小型确认：`400px`
  - 常规编辑：`520px`
  - 复杂表单：`680px`
- 默认使用 `align-center`，容器圆角保持 `rounded-2xl`。
- 表单优先 `label-position="top"`，避免左对齐标签压缩横向空间。
- 开关、状态切换等组合控件优先放进 `border border-gray-200 rounded-xl bg-gray-50` 容器，避免裸露控件漂浮。
- 通用新建/编辑弹窗默认优先使用 `EmberFormDialog`：组件自动将固定像素宽度（如 `520px`、`680px`）转换为 `min(<width>, calc(100vw - 2rem))` 以防止移动端横向溢出，并通过全局 `.ember-form-dialog` 统一承载 `.el-dialog__header`、`.el-dialog__body`、`.el-dialog__footer` 的内边距与分割线，不要在每个页面重复包裹 `p-6 pt-2` 或 `px-6 pb-6`。
- 当弹窗只是在做标准后台表单时，应先复用通用容器，再决定是否需要局部补样式；不要反过来先写一套局部 dialog 再讨论是否抽组件。
- 若弹窗内容高度定制、暂时不能直接接入 `EmberFormDialog`，也必须复用统一 dialog chrome（当前对应 `ember-form-dialog` 语义），不要再做第三套 header / body / footer 样式。
- 弹窗内部字段继续遵守全局表单基线：文本输入用 `input-ember`，普通下拉用 `form-select`，日期输入用 `form-date`，数字输入用 `form-number`。

### 8.2 徽章与状态标签

- 状态标签优先使用浅底语义色，不直接用高饱和纯色块作为默认态。
- 推荐映射：
  - 成功/有效：`bg-green-50 text-green-700`
  - 警告/待处理：`bg-amber-50 text-amber-700`
  - 错误/过期：`bg-red-50 text-red-700`
  - 信息/中性：`bg-sky-50 text-sky-700` 或 `bg-gray-100 text-gray-600`
- 若标签承担更强状态提示，可追加细边框：`border border-{color}-100`。
- 允许搭配状态点或图标，但颜色不能成为唯一状态表达。

### 8.3 空状态

- 空状态优先放在白底卡片或白底区块内，不把 `el-empty` 直接裸放在页面底色上。
- 高重复空状态默认优先使用 `EmberEmptyStateCard`，不要反复手写 `border-dashed border-gray-200 bg-gray-50` 容器。
- 默认结构：标题 + 一句补充说明；需要引导动作时再增加次要按钮。
- 中性空状态使用默认样式；涉及权限锁定、订阅过期、风险提示这类场景时，允许使用风险态。
- 空状态文案保持克制，先说明“当前没有什么”，再说明“下一步能做什么”。

## 9. 响应式策略

- 断点基线：
  - 默认：手机单列
  - `md`：双列或更宽表头布局
  - `lg`：桌面控制台，侧边栏固定展开
  - `xl`：更高密度网格和更宽内容区
- 页头、筛选区、操作区默认按“移动优先”书写：先纵向堆叠，再在 `md`/`lg` 做横向展开。
- 控制台布局只在 `lg` 切换侧边栏模式；不要在多个断点频繁切换信息架构。
- 数据卡片、海报网格、统计块等组件，优先通过列数变化适配，而不是缩小到难以点击的尺寸。
- 移动端抽屉、下拉、弹层必须保证关闭入口始终可见。

## 10. 无障碍与动效

- 必须尊重 `prefers-reduced-motion`，并提供全局兜底，而不是只靠单个组件自觉处理。
- 图标按钮必须提供 `aria-label`。
- 可点击元素必须有 `cursor-pointer`，避免交互性表达依赖猜测。
- 使用 `role="tablist" / "tab" / "tabpanel"` 时，必须同时提供匹配的键盘交互，不允许只贴静态 ARIA 属性。
- 禁止 emoji 作为 UI 图标；统一使用组件图标、SVG、CSS 徽章或文字。
- 颜色不是唯一状态表达，必须配合文字、图标、标签或位置关系。
- 不要移除焦点可见性；若自定义样式覆盖默认焦点环，必须提供等价替代。
- 移动端菜单开关、关闭按钮等核心操作的无障碍文案应与界面语言一致。

## 11. 反模式（禁止）

- 标题与筛选并排且造成大面积留白
- 单筛选项强行使用多列布局导致画面松散
- 同一筛选区同时出现“查询 + 刷新”重复动作；多数据区的页面级全量刷新必须放在页头 actions 并与筛选语义分离
- 无 label，仅靠 placeholder 的筛选输入
- 同类页面按钮对齐方式不一致
- 侧边栏、抽屉、图标按钮缺失可点击态或无障碍标注
- 把 proposal 里的临时决策长期当成现行规范，而不提炼进 `docs/reference/`

## 12. 页面开发检查清单

1. 是否使用统一列表骨架（Header Card + Table Card）？
2. 筛选输入是否有可见 label、统一高度（42px）？
3. 查询/重置按钮是否右对齐且顺序固定？
4. 如场景复杂，是否需要展示“已生效筛选”并支持清空？
5. 是否删除了重复语义操作（例如刷新）？
6. 表格/分页是否采用统一容器样式？
7. 是否通过移动端与桌面端断点检查？
8. 侧边栏、抽屉、顶部操作区是否遵守同一套导航和关闭模式？
9. 同一页面的主操作按钮、推荐操作区、表单提交按钮是否保持统一颜色语义？
10. 对话框宽度、表单布局、状态标签是否符合当前规范，而不是各写一套？
11. 图标按钮是否补了 `aria-label`，可点击元素是否补了 `cursor-pointer`？
12. 是否错误使用大面积深色卡片制造强调，导致页面出现第二套视觉系统？
