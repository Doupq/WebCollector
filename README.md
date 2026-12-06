# WebCollector

WebCollector 是一个基于 Wails 3 的 Windows 桌面应用，目标是实现本地网页内容采集、资源下载和结构化归档。

项目计划主要用于日语学习资料整理，包括网页题目、选项、答案、解析、汉字假名、语法、词汇以及相关音频资源。

> 注意：目前项目处于基础工程初始化阶段，网页采集、内容解析、音频下载和 Markdown 导出等业务功能尚未完成。

## 技术栈

| 技术 | 用途 |
|---|---|
| Go | 后端业务逻辑 |
| Wails 3 | 桌面应用框架 |
| Vue 3 | 前端界面 |
| TypeScript | 前端开发语言 |
| Vite | 前端构建工具 |
| goquery | 计划使用的 HTML 解析库 |
| Playwright Go | 计划使用的浏览器自动化工具 |
| Go net/http | HTTP 请求与资源下载 |

本项目计划采用纯 Go 后端，不需要安装 Python。

## 开发环境

主要开发和运行平台：Windows 11。

| 软件 | 版本要求 |
|---|---|
| Go | 1.26 或更高版本 |
| Node.js | 22 或更高版本 |
| npm | 随 Node.js 安装 |
| Wails CLI | 3.1.0 |
| WebView2 Runtime | Windows 桌面运行环境 |

## 获取项目

```powershell
git clone https://github.com/Doupq/WebCollector.git
cd WebCollector
```

## 安装依赖

在项目根目录执行：

```powershell
cd frontend
npm ci
cd ..
```

Go 依赖可以通过以下命令整理：

```powershell
go mod tidy
```

## 启动开发环境

在项目根目录执行：

```powershell
wails3 dev
```

## 构建 Windows 应用

在项目根目录执行：

```powershell
wails3 build
```

构建产物默认输出到：

```text
bin/
```

## 单独构建前端

进入 frontend 目录：

```powershell
cd frontend
npm run build
```

## 项目目录

```text
WebCollector/
├── build/                  # Wails 构建配置和平台资源
├── frontend/               # Vue 3 + TypeScript 前端
│   ├── bindings/           # Wails 自动生成的 TypeScript 绑定
│   ├── public/             # 静态资源
│   └── src/                # 前端源代码
├── .gitignore
├── go.mod                  # Go 模块和依赖
├── go.sum                  # Go 依赖校验
├── main.go                 # 应用入口
├── greetservice.go         # 当前示例服务
├── Taskfile.yml            # 项目任务配置
└── README.md
```

## 开发规划

后续计划逐步实现：

1. 浏览器页面访问与登录状态管理。
2. 网页 HTML 内容获取与解析。
3. 日语学习题目、选项、答案和解析提取。
4. 汉字假名、语法和词汇信息整理。
5. MP3 音频及图片等资源下载。
6. Markdown 和 JSON 结构化导出。
7. 本地资源管理与下载记录。
8. 完善桌面应用界面和异常处理。

## 内容使用说明

请仅采集自己有权访问和保存的内容，并遵守目标网站的服务条款、版权要求及访问控制。项目不以绕过登录、付费限制或其他访问控制措施为目的。