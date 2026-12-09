# Apifox MCP Server

用 Go 实现的本地 stdio MCP 服务。Codex 可以列出 Apifox 项目，查询、修改和核对接口文档。服务调用官方 Apifox CLI，沿用 CLI 当前登录账号的项目和分支权限。

## 依赖

- **Go 1.25 或以上**，用于从源码构建。运行已编译的二进制时无需安装 Go。
- **Node.js、npm 和 Apifox CLI**。服务运行所在的机器须能执行 CLI。已验证 Apifox CLI 2.2.12，建议先使用此版本。
- **Apifox 账号和访问令牌**。用运行 MCP 服务的系统账号登录 CLI，并确保该 Apifox 账号有目标项目和分支的读写权限。
- **Codex CLI** 或能够启动 stdio MCP 服务的客户端。

## 安装和接入 Codex

### 1. 安装并登录 Apifox CLI

在 Apifox 的账号设置中创建访问令牌。按 `apifox auth login` 的提示完成登录。

```bash
npm install -g apifox-cli@2.2.12
apifox --version
apifox auth login
apifox auth status
apifox project list
```

如果还不知道分支名称，可将示例中的项目 ID 换成实际值，再执行 `apifox branch list --project 123456 --type all`。

### 2. 编译并注册 MCP 服务

在仓库根目录执行：

```bash
mkdir -p bin
go build -o bin/apifox-mcp-server .
codex mcp add apifox --env APIFOX_CLI_PATH="$(command -v apifox)" -- "$(pwd)/bin/apifox-mcp-server"
codex mcp list
```

新开 Codex 会话，用 `/mcp` 查看 Apifox 工具。若用 IDE 或手动配置，可在 Codex 的 `config.toml` 加入以下配置，并替换绝对路径。CLI 注册和手动配置选一种即可。 [Codex MCP 文档](https://learn.chatgpt.com/docs/extend/mcp?surface=cli)

```toml
[mcp_servers.apifox]
command = "/absolute/path/to/bin/apifox-mcp-server"
tool_timeout_sec = 120

[mcp_servers.apifox.env]
APIFOX_CLI_PATH = "/absolute/path/to/apifox"
```

`APIFOX_CLI_PATH` 可省略，服务会从自己的 `PATH` 查找 `apifox`。通过 npm 安装的 CLI 还需要在该 `PATH` 中找到 `node`。各 CLI 子命令的执行超时为 30 秒。

## 在 Codex 中使用

### 列出项目

`apifox_list_projects` 接受 `{}`，返回当前登录账号可访问的项目。传入 `{"teamId": 123456}` 可按团队筛选。每个项目包含 `id`、`name` 和 `description`，其中 `id` 可用作接口工具的 `projectId`。

### 编辑接口文档

可以直接告诉 Codex：“在 Apifox 项目 123456 的 api-review 分支查找 GET /api/users/{id}，把接口描述改成‘按用户 ID 查询详情’，然后从同一分支回读验证。”

以下是这一流程对应的工具参数。项目、分支和接口 ID 均为示例。

### 查找接口

`apifox_find_endpoint` 按 HTTP 方法和路径精确匹配。方法忽略大小写，路径区分大小写。唯一匹配时返回 `status: "found"`、`endpointId` 和当前 `definition`。无匹配返回 `not_found`。多个匹配返回 `ambiguous` 及候选项，可按名称和 ID 确定目标。

```json
{
  "projectId": 123456,
  "branch": "api-review",
  "method": "GET",
  "path": "/api/users/{id}"
}
```

### 更新接口

`apifox_write_endpoint` 要求明确指定项目和分支，更新时需提供接口 ID。工具用 CLI schema 校验后，仅向 CLI 提交 `fields` 中的顶层字段。

```json
{
  "projectId": 123456,
  "branch": "api-review",
  "endpointId": 789012,
  "fields": {
    "description": "按用户 ID 查询详情"
  }
}
```

对象和数组以整个顶层字段为单位替换。比如改某一条响应时，从 `definition.responses` 复制完整数组，编辑目标项后提交完整数组。只提交一条响应会替换原数组。清空数组可提交 `[]`，前提是该字段的 CLI schema 接受空数组。

### 创建接口

同一个写入工具支持显式创建。将 `create` 设为 `true`，省略 `endpointId`，并提供 `method` 和 `path`。

```json
{
  "projectId": 123456,
  "branch": "api-review",
  "create": true,
  "fields": {
    "name": "查询用户详情",
    "method": "get",
    "path": "/api/users/{id}"
  }
}
```

写入成功会返回目标项目、分支、写入结果和用于验证的 `expected`。若创建已成功但 CLI 无法返回可识别的 ID，状态为 `created_id_unknown`，可按方法和路径查出 ID 后验证。若创建时超时，先查目标分支判断是否已创建，再决定是否重试。

### 回读验证

`apifox_verify_endpoint` 每次都调用 CLI，从指定项目和分支重新按 ID 读取接口。可以直接使用写入返回的 `expected`，也可以传入需要额外核对的字段。

```json
{
  "projectId": 123456,
  "branch": "api-review",
  "endpointId": 789012,
  "expected": {
    "description": "按用户 ID 查询详情"
  }
}
```

全部匹配时返回 `verified: true`。否则 `differences` 包含字段名、期望值、实际值以及字段是否存在。对象键的顺序不影响比较，数组顺序参与比较。服务端补充默认值或生成 ID 时，严格比较会报告差异。

## 排查问题

| 现象 | 检查方式 |
| --- | --- |
| Codex 启动 MCP 失败 | 检查二进制路径、执行权限和 `APIFOX_CLI_PATH`，并确认 MCP 进程能找到 `node`。 |
| Apifox 返回认证或权限错误 | 用运行 MCP 服务的账号执行 `apifox auth status` 和 `apifox project list`，检查登录状态和分支权限。 |
| 找不到分支或接口 | 核对项目 ID 和分支，检查路径大小写及模板参数名。接口工具都必须提供分支，主分支也应显式传入 `main`。 |
| 更新字段校验失败 | 查看工具返回的错误和字段路径。可用 `apifox cli-schema get endpoint-update` 查看本机 CLI 支持的原生字段和数据结构。 |
| MCP 已加载但版本较旧 | 重新编译二进制，再新开 Codex 会话以启动新进程。 |

开发检查可运行 `go test ./...` 和 `go vet ./...`。
