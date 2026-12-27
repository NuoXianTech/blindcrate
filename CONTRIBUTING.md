# 贡献指南

感谢您有兴趣为本项目做出贡献！我们欢迎各种形式的贡献，但请先阅读如下文档，以节省您和我们的时间。

当您在使用 Claude Code, Gemini CLI 等 Vibe-coding 工具时，推荐将此文档内容附加到上下文内。

## 我们不接受的更改

出于包括但不限于项目可持续性与可维护性考虑，我们不接受如下类型的更改。  
如果您提交的 PR 包含以下类型的更改，我们可能会包括但不限于忽略、关闭或要求您更改 PR 内容。

- 导致项目整体性能下降的更改；
- 仅修改注释、空格、格式的小 PR；
- 仅修正无影响力的拼写错误（typo）或代码注释，不提升可读性或准确性；
- 重构已稳定工作的逻辑而不带来可维护性或功能上的实质提升；
- 未经讨论的接口或 API 命名改动。

**请注意：判断标准不是改动大小，而是改动是否有实际作用。**

为提高协作效率，我们建议您在提交 PR 前，先通过 Issue 简要说明动机与背景。  

## 在编写代码前

1. 请仔细阅读[贡献者许可协议](/CLA.md)，您提交 PR 默认您已经阅读并同意该协议。
2. 请预先构想您的更改，并确保它不在**我们不接受的更改**列表中。

## 贡献步骤

1. **Fork 本仓库** 并创建您的分支（建议使用有意义的分支名）。
2. **编写代码**，确保遵循项目的代码风格和最佳实践。
3. **添加/更新测试**，确保您的更改不会破坏现有功能。
4. **本地测试**，确认所有测试通过。
5. **提交 Pull Request**，请详细描述您的更改内容和动机。


## 代码规范

### 通用

所有 PR ，需至少有一位具有写权限的协作者 Approve 后再合并。

### 后端

**基础检查**

需要通过 CodeQL 扫描，较长的代码建议增加 Copilot 检查。

**目录与命名**

- 业务模块放在 `internal/apps`，管理接口放在对应的子包，如 `match/matchadmin`
- 包名用小写，如 `tracing`。文件名用小写，单词间用下划线分隔，如 `public_id.go`
- 路由在 `internal/router` 注册，业务包用 `handler.go` 处理 HTTP 请求
- 中间件用 `middleware.go`，错误定义用 `errors.go`，业务逻辑按职责拆分

**API 文档**

所有接口需要写 Swagger 文档，提交前通过 make swagger 更新文档后再提交。

**响应格式**

```json
# 响应数据最外层有两个字段，error_msg 和 data
{
    "error_msg": "",
    "data": null
}

# 如果是非列表数据
{
    "error_msg": "",
    "data": {}
}

# 如果是分页数据
{
    "error_msg": "",
    "data": {
        "total": 0,
        "results": []
    }
}
```

**数据库**

- 禁止使用外键，但需要保留对应字段的索引；
- 字段如有默认值，需要与 struct 默认值相同，如 nil，0，false，空字符串等，避免初始化时未填写或漏填写导致的数据异常。

### 前端

**基础检查**

代码需要通过 ESLint 检查和 CodeQL 扫描。

**类型安全**

- 禁止使用 `any` 类型，`any` 类型绕过了 TypeScript 的类型检查系统，会导致潜在的运行时错误；
- `unknown` 是类型安全的 `any`，但必须立即进行类型断言或类型收窄；
- `never` 类型表示永远不会发生的值类型，必须谨慎使用，并提供清晰的注释说明。

**组件规范**

- 业务组件放在 `features`，公共组件放在 `components/common`
- 布局、表单和 Shadcn UI 组件分别放在 `components/layout`、`components/form` 和 `components/ui`
- 通用 Hooks 放在 `hooks`，业务专用 Hooks 放在对应模块的 `hooks` 目录
- 常规图标使用 Lucide，自定义图标放在 `components/icons`，使用命名导出
- 业务组件文件用 PascalCase，如 `VenueCard.tsx`
- 目录、工具和 Shadcn UI 组件文件用 kebab-case，Hook 文件以 `use-` 开头

**服务层**

- 接口服务按业务划分，请求和响应类型统一放在各模块的 `types.ts` 中
- 玩家页面只引入玩家服务，管理页面按需引入管理服务

**如何新建接口服务**

1. **创建目录**，以对局服务为例，管理端文件按需添加。

   ```
   lib/services/match/
   ├── types.ts                # 请求和响应类型
   ├── match.service.ts        # 玩家服务
   ├── match-admin.service.ts  # 管理服务
   ├── index.ts                # 玩家服务和类型入口
   └── admin.ts                # 管理服务入口
   ```

2. **实现服务类**，继承 `BaseService`，路径省略统一前缀 `/api/v1`。管理服务的 `basePath` 设为 `/admin`。

   ```typescript
   // match.service.ts
   import {BaseService} from '../core';
   import type {MatchView} from './types';

   export class MatchService extends BaseService {
     static getCurrentMatch() {
       return this.get<MatchView | null>('/matches/current');
     }
   }
   ```

3. **分别导出玩家和管理服务**

   ```typescript
   // index.ts
   export * from './match.service';
   export * from './types';

   // admin.ts
   export {MatchAdminService} from './match-admin.service';
   ```

**使用方法**

```typescript
// 玩家页面
import {MatchService} from '@/lib/services/match';

const match = await MatchService.getCurrentMatch();
```

```typescript
// 管理页面
import {MatchAdminService} from '@/lib/services/match/admin';

const page = await MatchAdminService.listMatches({current: 1, size: 20});
```
