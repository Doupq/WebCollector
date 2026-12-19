# WebCollector

WebCollector 是一个基于 Wails 3、Go、Vue 3 和 TypeScript 的 Windows 桌面网页资料采集工具。它将用户有权访问的网页正文、链接、图片和音频整理为本地资料包，方便归档、阅读和迁移。

项目最初面向日语学习资料整理，也可用于保存普通网页文章、图片画廊和音频学习材料。项目不提供视频下载，也不以绕过登录、付费限制、DRM 或其他访问控制为目的。

## 当前功能

- HTTP / HTTPS 页面请求、重定向处理、大小限制和页面请求诊断。
- HTML 标题、描述、正文、链接、图片和音频解析。
- 图片及音频资源下载，包含并发控制、失败重试、MIME/文件签名校验和内容去重。
- 图片/音频资源上下文记录，例如所在区域、元素类型、周围描述和页面位置。
- 资源完整性检查及下载诊断。
- 输出便携式资料包：`index.md`、`result.json`、`images/` 和 `audio/`。
- 后台采集任务、实时进度、取消任务和任务结果查询。
- 本机持久化采集历史；应用重新启动后可查看已完成任务，意外中断的任务会标记为失败。
- 前端支持查看历史任务、重新打开结果和删除/清空历史记录。

## 技术栈

| 技术 | 用途 |
|---|---|
| Go | 页面请求、解析调度、资源下载、导出和任务管理 |
| Wails 3 | Windows 桌面应用及 Go/前端绑定 |
| Vue 3 | 用户界面 |
| TypeScript | 前端类型与业务逻辑 |
| Vite | 前端构建 |
| goquery | HTML 解析 |
| Go `net/http` | 网页与资源请求 |

后端使用 Go 实现，不需要 Python。

## 开发环境

- Windows 11
- Go 1.26 或更高版本（以 `go.mod` 为准）
- Node.js 22 或更高版本
- npm
- Wails CLI 3.1.0
- WebView2 Runtime

## 安装与运行

```powershell
git clone https://github.com/Doupq/WebCollector.git
cd WebCollector
cd frontend
npm ci
cd ..
wails3 dev
```

## 构建

```powershell
# 前端
cd frontend
npm run build
cd ..

# Go 测试与编译
go test -count=1 ./...
go build .

# Wails Windows 应用
wails3 build
```

## 项目目录

```text
WebCollector/
├── build/                  # Wails 构建配置和平台资源
├── frontend/
│   ├── bindings/           # Wails 自动生成的 TypeScript 绑定
│   ├── public/             # 静态资源与样式
│   └── src/                # Vue 前端
├── internal/
│   ├── collector/          # 页面采集流程与质量检查
│   ├── exporter/           # Markdown / JSON 资料包导出
│   ├── fetcher/            # 图片、音频下载和批处理
│   └── parser/             # HTML 与媒体资源解析
├── collectionservice.go    # 桌面服务与采集入口
├── collectiontask.go       # 后台任务生命周期
├── collectionhistory.go    # 本机任务历史持久化
├── collectionprogress.go   # 实时进度事件
├── main.go                 # Wails 应用入口
├── go.mod
└── README.md
```

## 本地数据

- 默认采集输出目录：`用户下载目录/WebCollector_Output/`。
- 任务历史保存在操作系统用户配置目录下的 `WebCollector/collection-history.json`。
- 任务历史与程序安装目录分离，升级或卸载程序不会自动删除采集资料。
- 清空任务历史只删除历史索引，不会删除已导出的资料包。

## 后续开发计划

1. 动态网页渲染：接入 Playwright Go，支持 JavaScript 页面、等待加载和滚动触发的懒加载资源。
2. 登录会话：支持用户主动导入/管理 Cookie，并明确提示会话过期；不绕过网站权限。
3. 批量采集：多网址队列、并发上限、单项取消、失败重试和任务筛选。
4. 正文提取增强：改善文章正文识别、标题层级、列表、表格和代码块保留。
5. 任务管理增强：历史记录搜索、按状态筛选、重新执行失败任务。
6. 完整回归测试、Windows 构建和安装/升级验证。

## 内容使用说明

请仅采集自己有权访问和保存的内容，并遵守目标网站的服务条款、版权要求及访问控制。请勿将 Cookie、登录凭据或其他敏感信息提交到公共仓库。
