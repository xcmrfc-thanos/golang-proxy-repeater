# SM4-Golang-Proxy-Repeater

[![Go Version](https://img.shields.io/badge/Go-1.25.8-blue.svg)](https://golang.org)
[![License](https://img.shields.io/badge/License-MIT-green.svg)](LICENSE)
[![Build Status](https://img.shields.io/badge/Build-Passing-brightgreen.svg)]()

一个基于 Go 开发的轻量级 **国密 SM4 加解密反向代理**，专为 **无源码旧系统** 提供对外接口加解密能力：老系统端口不对外开放，前端通过本代理访问，传输层完成 SM4 加解密与必要的参数适配。

## 🎯 适用场景

- 老旧系统无源码或无法改造，需要对外接口支持 **传输加密**
- 只允许前端改造：前端加密 → 代理解密 → 调老系统 → 响应加密 → 返回前端
- 需要在 **不修改后端** 的前提下实现统一的 SM4 加解密、限流、请求追踪

## 🚀 特性

- **🔐 双密钥 SM4 加密**：请求 / 响应分别使用独立密钥，ECB + PKCS#5
- **🧩 统一入参设计**：GET `?data=<hex>` / POST `{"data":"<hex>"}`，加密前明文统一 JSON
- **🧠 智能参数展平**：解密后的 JSON 自动铺平为 query，透明转发老系统
- **📦 文件上传/下载透传**：路径前缀命中或 `multipart/*` 请求自动跳过加解密，流式转发，支持大文件
- **🧷 响应类型感知**：目标返回文件流/非文本响应，自动原样透传，避免二进制被加密损坏
- **🚦 URL 级滑动窗口限流**：按路径独立计数，精细化防刷
- **⚡ 高性能**：Go 原生 HTTP，连接池复用，支持高并发
- **📊 实时监控**：`/_stats` 限流统计、`/_ping` 健康检查、`X-Request-ID` 追踪

## 📋 目录

- [快速开始](#快速开始)
- [安装部署](#安装部署)
- [配置说明](#配置说明)
- [使用示例](#使用示例)
- [API文档](#api文档)
- [工作原理](#工作原理)
- [性能优化](#性能优化)
- [常见问题](#常见问题)
- [贡献指南](#贡献指南)
- [许可证](#许可证)

## 🚀 快速开始

### 基本用法

```bash
# 使用默认配置启动
./SM4ZServer-windows-amd64 --port 18090 --target 192.168.1.126:8080

# 使用自定义密钥
./SM4ZServer-windows-amd64 \
  --port 18090 \
  --request-key 1809012345678910 \
  --response-key 9876543210987654 \
  --target 192.168.1.126:8080 \
  --data-key data
```

### 启用限流

```bash
# 60秒内最多10次请求
./SM4ZServer-windows-amd64 \
  --port 18090 \
  --target 192.168.1.126:8080 \
  --rate-limit 60,10
```

## 📦 安装部署

### 方式一：直接下载

1. 从 [Releases](https://github.com/your-repo/releases) 下载对应平台的二进制文件
2. 解压并赋予执行权限
3. 运行程序

### 方式二：源码编译（单平台）

```bash
# 克隆仓库
git clone https://github.com/your-repo/sm4-golang-proxy-repeater.git
cd sm4-golang-proxy-repeater

# 编译
go build -ldflags="-s -w" -o SM4ZServer main.go

# 运行
./SM4ZServer --port 18090 --target 127.0.0.1:8080
```

### 方式三：一键跨平台打包（Windows）

项目根目录提供 `build.bat`，一次构建 **Windows amd64 / Windows 386 / Linux amd64** 三个平台：

```bat
build.bat
```

输出：

| 平台 | 文件 | 体积（参考） |
|------|------|--------------|
| Windows 64 位 | `SM4ZServer-windows-amd64.exe` | ~6.3 MB |
| Windows 32 位 | `SM4ZServer-windows-386.exe` | ~6.1 MB |
| Linux 64 位 | `SM4ZServer-linux-amd64` | ~6.2 MB |

> 已启用 `-ldflags "-s -w"` 去除调试符号，体积更小。

### 方式四：Docker部署

```dockerfile
FROM golang:1.25-alpine AS builder
WORKDIR /app
COPY . .
RUN go build -ldflags="-s -w" -o SM4ZServer main.go

FROM alpine:latest
RUN apk --no-cache add ca-certificates
WORKDIR /root/
COPY --from=builder /app/SM4ZServer .
EXPOSE 18090
CMD ["./SM4ZServer", "--port", "18090", "--target", "127.0.0.1:8080"]
```

## ⚙️ 配置说明

### 命令行参数

| 参数               | 类型 | 默认值 | 说明 |
|------------------|------|--------|------|
| `--port`         | string | 18090 | 代理服务监听端口 |
| `--request-key`  | string | 1809012345678910 | 请求解密SM4密钥（16字节） |
| `--response-key` | string | 1809012345678910 | 响应加密SM4密钥（16字节） |
| `--target`       | string | 127.0.0.1:8080 | 目标服务器地址 |
| `--data-key`     | string | data | 数据键名 |
| `--timeout`      | int | 30 | HTTP请求超时时间（秒） |
| `--rate-limit`   | string | 60,60 | 限流配置（时间窗口秒数,最大请求数） |
| `--skip-paths`   | string | /upload,/download,/file,/static | 跳过加解密的路径前缀（文件上传/下载） |

### 环境变量

支持通过环境变量配置：

```bash
export SM4_PROXY_PORT=18090
export SM4_REQUEST_KEY=1809012345678910
export SM4_RESPONSE_KEY=9876543210987654
export SM4_TARGET=192.168.1.126:8080
```

## 📝 使用示例

### 1. 基本代理转发

**客户端请求：**
```bash
# GET请求
curl "http://localhost:18090/api/test?data=a1b2c3d4e5f6"

# POST请求
curl -X POST "http://localhost:18090/api/test" \
  -H "Content-Type: application/json" \
  -d '{"data": "a1b2c3d4e5f6"}'
```

**代理转发：**
```
客户端 → 代理服务器（解密） → 目标服务器 → 代理服务器（加密） → 客户端
```

### 2. JSON参数自动转换

**客户端请求：**
```bash
curl "http://localhost:18090/api/test?data=加密的{\"pageNum\":1,\"pageSize\":10}"
```

**解密后转发：**
```
GET /api/test?pageNum=1&pageSize=10
```

### 3. 前端接入（axios）

项目 `examples/axios-sm4.js` 提供开箱即用的 axios 封装（基于 `sm-crypto`），自动完成加密请求、解密响应、文件上传/下载透传等。

```js
import http from './examples/axios-sm4.js';

// 业务层完全无感，像调普通接口一样
const { list } = await http.get('/api/user/list', { params: { pageNum: 1, pageSize: 10 } });
await http.post('/api/user/create', { name: '张三', age: 18 });

// 文件上传：自动走透明转发，不加密
const form = new FormData(); form.append('file', file);
await http.post('/upload/avatar', form);
```

### 4. 文件上传 / 下载透传

```bash
# 路径命中 --skip-paths（默认 /upload,/download,/file,/static）→ 原样转发
curl -F "file=@./avatar.png" http://localhost:18090/upload/avatar
curl -o file.zip http://localhost:18090/download/123
```

### 5. 限流控制

**正常响应：**
```http
HTTP/1.1 200 OK
X-RateLimit-Limit: 10
X-RateLimit-Remaining: 7
Content-Type: application/json

{"data": "加密的响应数据"}
```

**限流触发：**
```http
HTTP/1.1 429 Too Many Requests
X-RateLimit-Limit: 10
X-RateLimit-Remaining: 0
X-RateLimit-Reset: 1640995200

请求过于频繁，请稍后再试
```

## 📚 API文档

### 代理接口

所有通过代理的请求都会自动进行SM4加解密处理。

### 统计接口

#### 获取限流统计信息

```http
GET /_stats
```

**响应示例：**
```json
{
  "url_stats": {
    "/api/test": {
      "current_requests": 3,
      "max_requests": 5,
      "remaining": 2,
      "window_size": 60
    },
    "/api/user": {
      "current_requests": 1,
      "max_requests": 5,
      "remaining": 4,
      "window_size": 60
    }
  },
  "total_urls": 2,
  "window_size": 60,
  "timestamp": 1640995140
}
```

### 响应头说明

| 响应头 | 说明 |
|--------|------|
| `X-Request-ID` | 请求唯一标识 |
| `X-Proxy-Server` | 代理服务器标识 |
| `X-RateLimit-Limit` | 限流最大请求数 |
| `X-RateLimit-Remaining` | 剩余可用请求数 |
| `X-RateLimit-Reset` | 限流重置时间戳 |

## 🔄 工作原理

### 请求处理流程

```
客户端(加密)
   │
   ▼
┌──────────────────────────┐
│  限流检查 (URL 级滑动窗口) │
└──────────┬───────────────┘
           ▼
   命中 skip-paths / multipart ?
           │
  ┌────────┴────────┐
  │                 │
 是(透明转发)       否(加解密代理)
  │                 │
  │                 ▼
  │          解密请求 (request-key)
  │                 │
  │                 ▼
  │          GET→query / POST→JSON body
  │                 │
  ▼                 ▼
 目标服务器 ◄──────  转发到目标
  │                 │
  ▼                 ▼
 原样返回     ┌────────────────┐
              │响应为文本/JSON?│
              └───┬────────────┘
                  ▼
         是 → 整体加密(response-key) → {"data":"<hex>"}
         否 → 原样透传（文件流等）
```

1. **接收请求**：代理服务器接收客户端加密请求
2. **限流检查**：按 URL 路径滑动窗口判定
3. **跳过判定**：路径前缀命中（`/upload`、`/download` 等）或 `multipart/*` → 透明转发
4. **解密请求**：使用 request-key 解密
5. **智能适配**：GET 将 JSON 展平为 query；POST 明文直接作 JSON body
6. **转发请求**：调用老系统目标接口
7. **响应判定**：非文本响应（文件流）透传；文本/JSON 响应整体加密
8. **返回结果**：`{"data":"<hex>"}` 回给前端

### 数据格式

#### 请求格式

**GET请求：**
```
?data=hex编码的SM4加密数据
```

**POST请求：**
```json
{
  "data": "hex编码的SM4加密数据"
}
```

#### 响应格式

```json
{
  "data": "hex编码的SM4加密数据"
}
```

## ⚡ 性能优化

### 已实现的优化

- **连接池**：HTTP客户端使用连接池，减少连接开销
- **并发安全**：使用读写锁保护加密操作
- **内存优化**：智能清理过期请求记录
- **超时控制**：防止长时间阻塞

### 性能指标

- **并发处理**：支持1000+并发请求
- **响应时间**：平均响应时间 < 10ms
- **内存占用**：低内存占用，适合容器化部署
- **CPU使用率**：高效利用CPU资源

## ❓ 常见问题

### Q: 如何生成SM4密钥？

A: SM4密钥必须是16字节（128位），可以使用以下方式生成：

```bash
# 使用OpenSSL
openssl rand -hex 16

# 使用Go
go run -c 'package main; import ("crypto/rand"; "encoding/hex"; "fmt"); func main() { b := make([]byte, 16); rand.Read(b); fmt.Println(hex.EncodeToString(b)) }'
```

### Q: 如何配置不同的密钥？

A: 使用 `--request-key` 和 `--response-key` 参数：

```bash
./SM4ZServer \
  --request-key 1809012345678910 \
  --response-key 9876543210987654
```

### Q: 限流配置的最佳实践？

A: 根据业务需求配置（每个URL路径独立限流）：

- **API接口**：`--rate-limit 60,100`（每个路径60秒内100次）
- **登录接口**：`--rate-limit 60,5`（每个路径60秒内5次）
- **文件上传**：`--rate-limit 300,10`（每个路径5分钟内10次）
- **严格限制**：`--rate-limit 60,1`（每个路径60秒内1次）

### Q: 如何监控代理服务状态？

A: 访问 `/_stats` 端点获取实时统计信息，或查看日志输出。

## 🤝 贡献指南

我们欢迎所有形式的贡献！

### 开发环境

1. 确保Go版本 >= 1.22
2. 克隆仓库：`git clone https://github.com/your-repo/sm4-golang-proxy-repeater.git`
3. 安装依赖：`go mod download`
4. 运行测试：`go test ./...`

### 提交规范

- 使用清晰的提交信息
- 添加必要的测试用例
- 更新相关文档
- 遵循Go代码规范

### 问题反馈

- 使用 [Issues](https://github.com/your-repo/issues) 报告问题
- 提供详细的复现步骤
- 包含系统环境和版本信息

## 📄 许可证

本项目采用 [MIT License](LICENSE) 开源许可证。

## 🙏 致谢

感谢所有为这个项目做出贡献的开发者！

---

## 📌 迭代记录

### 2026-04-21 统一入参 / 文件透传 / 前端示例

- 【本次功能】
  - 升级 Go 版本声明到 `1.25.8`
  - 重构请求处理流程，新增 **跳过加解密路径** 能力（`--skip-paths`），用于文件上传/下载透明转发
  - 请求端自动识别 `multipart/form-data`，命中则走透传
  - 响应端按 Content-Type 判断：非文本/非 JSON 响应（文件流）自动透传，避免把二进制内容加密造成乱码
  - 统一 GET / POST 入参设计：
    - GET/DELETE：`?data=<sm4_hex>`
    - POST/PUT/PATCH：`{"data":"<sm4_hex>"}`
    - 加密前明文统一为 JSON 字符串，解密后 GET 铺平为 query / POST 作为 JSON body
  - 响应统一结构：`{"data":"<目标响应体整体加密后的hex>"}`
  - 新增健康检查端点 `/_ping`
  - 拆分/清理重复逻辑，修复 `err` 变量遮蔽隐患，`copyRequestHeader` 抽公共方法
  - 新增前端 axios 统一封装示例：[examples/axios-sm4.js](examples/axios-sm4.js)

- 【参考文件】
  - `main.go`：整体重构
  - `go.mod`：Go 版本声明
  - `examples/axios-sm4.js`：前端 axios 拦截器封装
  - `readme.md`：新增 `--skip-paths` 参数说明与本章节

- 【差距总结】
  - 已实现：文件上传下载跳过、GET/POST 统一入参、响应结构统一、axios 示例
  - 未实现（按本次需求明确略过）：uniapp/ajax 的对应示例（前端可在 axios 示例基础上替换请求底层即可）
  - 安全建议（后续可扩展）：SM4 当前为 ECB 模式，生产环境建议升级为 CBC/GCM 并引入 IV 与签名校验

### 使用约定（前端接入）

1. 业务参数打包成 JSON：`JSON.stringify({pageNum:1,pageSize:10})`
2. 用 SM4/ECB/PKCS#5 加密，输出 hex
3. GET：`GET /api/xxx?data=<hex>`；POST：`POST /api/xxx { "data":"<hex>" }`
4. 响应 `{"data":"<hex>"}` → 解密 → `JSON.parse` 得到目标服务原始 JSON
5. 文件上传/下载路径（默认 `/upload`、`/download`、`/file`、`/static`）自动透传

---

**⭐ 如果这个项目对您有帮助，请给我们一个Star！**
