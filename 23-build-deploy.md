# Build, Deploy & Release

Asika produces two binaries — `asika` (CLI) and `asikad` (daemon) — and ships them via multiple packaging formats. The build system supports local development builds, cross-compilation, and CI-driven releases.

## Build System

The project uses a `build.sh` shell script for local builds and `.github/workflows/release.yml` for CI releases.

### Build Script Overview

`build.sh` provides a unified interface for all build-related tasks:

```bash
bash build.sh              # Build stripped binaries (default)
bash build.sh build        # Same as above
bash build.sh build-debug  # Build with debug symbols
bash build.sh dep          # Download and tidy dependencies
bash build.sh lint         # Run go fmt + go vet
bash build.sh test         # Lint + run all tests
bash build.sh clean        # Remove build artifacts
bash build.sh cross        # Cross-compile all platforms
bash build.sh serve        # Start asikad in background
bash build.sh stop         # Stop asikad
bash build.sh version      # Show version info
```

### Build Process

```mermaid
flowchart TD
    A[build.sh] --> B{Command}
    B -->|build| C[gen_version: YYYYMMDDSUFFIX-HASH]
    B -->|build-debug| D[No stripping, symbols preserved]
    B -->|cross| E[Cross-compile N platforms]

    C --> F[go build -ldflags]
    F --> G[asika binary]
    F --> H[asikad binary]
    G --> I[strip (optional)]
    H --> I
    I --> J[Done]

    E --> K[GOOS/GOARCH matrix]
    K --> L[linux/amd64, linux/arm64]
    K --> M[darwin/amd64, darwin/arm64]
    K --> N[windows/amd64]
    L --> O[dist/ directory]
    M --> O
    N --> O
```

### Version Generation

Versions follow a date-based scheme: `YYYYMMDD[SUFFIX]-[HASH]`

```go
func gen_version() {
    suffix="${1:-DEV}"
    date=$(date +%Y%m%d)
    hash=$(git rev-parse --short=7 HEAD 2>/dev/null || echo "dev")
    echo "${date}${suffix}-${hash}"
}
```

Suffix meanings:

| Suffix | Meaning | Use Case |
|--------|---------|----------|
| DEV (default) | Development | Local builds, testing |
| HF | Hotfix | Urgent bug fix (< CVSS 8) |
| CVE | Security | CVE security update (≥ CVSS 8) |
| DEP | Dependency | Go module dependency updates |
| REL | Release | Official release (used in CI cross-build) |

Example version strings: `20260516DEV-a1b2c3d`, `20260515CVE-e4f5g6h`

### Build Flags

The ldflags inject version information at compile time:

```bash
ldflags="-s -w -X 'asika/common/version.Version=${version}'"
if [ "$GOOS" = "linux" ]; then
    ldflags="$ldflags -X 'asika/common/version.Enabled=true'"
fi
```

- `-s -w`: Strip debug information (smaller binary, used in release builds)
- `-X 'asika/common/version.Version=...'`: Inject version string
- `-X '...Enabled=true'`: Feature toggle (currently linux-specific)

## Dependencies

Defined in `go.mod`:

| Category | Dependencies |
|----------|-------------|
| **Platform clients** | `google/go-github`, `gitlab-org/api/client-go`, `gitea/sdk/gitea`, `go-bitbucket`, `go-gerrit` |
| **Chat bots** | `telebot.v3`, `discordgo`, `slack-go`, `larksuite/oapi-sdk-go` |
| **HTTP server** | `gin-gonic/gin` |
| **Config parsing** | `BurntSushi/toml`, `pelletier/go-toml/v2`, `cobra` |
| **Storage** | `bbolt`, `mongo-driver/v2` |
| **Auth** | `golang-jwt/jwt/v5`, `x/crypto` |
| **Cron** | `robfig/cron/v3` |
| **Git ops** | `go-git/v5` |
| **Notifications** | `go-mail`, `go-git` |
| **File watching** | `fsnotify` |

All dependencies are version-pinned. The minimum Go version is `1.25.0`.

## CI Release Pipeline

The release workflow (`release.yml`) triggers on version tags (`v*`):

```yaml
on:
  push:
    tags: ['v*']
```

### Pipeline Stages

```mermaid
flowchart TD
    TAG[Tag: v*] --> BUILD[build: cross-compile]
    BUILD --> DEB[package-deb: .deb for amd64 + arm64]
    BUILD --> PKG[package-pkg: .pkg for macOS amd64 + arm64]
    BUILD --> INNO[package-inno: Windows .exe setup]
    BUILD --> DOCKER[package-docker: Docker image]
    DEB --> RELEASE[release: GitHub Release]
    PKG --> RELEASE
    INNO --> RELEASE
    DOCKER --> RELEASE
```

**Build stage** (`build`): Cross-compiles all platform/arch combinations:

| OS | Architectures | Binary Name |
|----|--------------|-------------|
| Linux | amd64, arm64 | `asikad-linux-{arch}`, `asika-linux-{arch}` |
| macOS | amd64, arm64 | `asikad-darwin-{arch}`, `asika-darwin-{arch}` |
| Windows | amd64 | `asikad-windows-amd64.exe`, `asika-windows-amd64.exe` |

Windows arm64 is skipped. All binaries are uploaded as artifacts.

**Packaging stages** run in parallel after the build stage:

| Stage | Platform | Output Format | Runner |
|-------|----------|---------------|--------|
| `package-deb` | Linux | `.deb` (dpkg) | ubuntu-latest |
| `package-pkg` | macOS | `.pkg` (macOS installer) | macos-latest |
| `package-inno` | Windows | `-setup.exe` (Inno Setup) | windows-latest |
| `package-docker` | Docker | Docker image | ubuntu-latest |

Each packaging stage:
1. Downloads the pre-built binary artifacts
2. Checks out the `AsikaProject/pack` repository (packaging scripts and assets)
3. Extracts the relevant tarball
4. Runs the platform-specific packaging script

**Packaging scripts** live in the separate `AsikaProject/pack` repository:
- `pack/scripts/package-deb.sh`
- `pack/scripts/package-pkg.sh`
- `pack/scripts/package-inno.sh`
- `pack/scripts/package-docker.sh`

**Release stage** aggregates all packages and creates a GitHub Release:

```
release-assets/
├── asika-linux-amd64.tar.gz
├── asika-linux-arm64.tar.gz
├── asika-darwin-amd64.tar.gz
├── asika-darwin-arm64.tar.gz
├── asika-windows-amd64.tar.gz
├── asikad-linux-amd64.sha256sum
├── asikad-darwin-amd64.sha256sum
├── asika-linux-amd64.deb, asika-linux-arm64.deb
├── asika-darwin-amd64.pkg, asika-darwin-arm64.pkg
├── asika-*-setup.exe
└── ChangeLog.md  (fetched from raw.githubusercontent.com)
```

### Docker Image

The Docker image is published to Docker Hub as `asikaproject/asika`. It uses the Linux amd64 binary and is built without CGO for maximum portability.

## Linux Packaging Structure

Each Linux tarball (`asika-linux-{arch}.tar.gz`) contains:

```
asika-linux-amd64/
├── asikad        # Daemon binary
├── asika         # CLI binary
├── asikad.service    # systemd service file
├── asikad.openrc     # OpenRC init script
├── asika.1           # Man page for CLI
├── asikad.1          # Man page for daemon
├── asika.html        # HTML documentation
└── asikad.html       # HTML documentation
```

The systemd service file enables running asikad as a managed daemon with auto-restart, logging, and standard lifecycle commands (`systemctl start/stop/restart asikad`).

## Local Development

```bash
# 1. Clone and enter directory
git clone https://github.com/AsikaProject/asika && cd asika

# 2. Download dependencies
go mod download

# 3. Build
bash build.sh build

# 4. (Optional) Run tests
bash build.sh test

# 5. Run the daemon
sudo ./asikad --config /path/to/config.toml

# 6. Run the CLI
./asika --help
```

The daemon requires:
- A valid TOML configuration file (generated via first-run wizard or manual creation)
- Platform API tokens (GitHub token, GitLab token, etc.) with appropriate permissions
- Network access to configured platforms
- Optional: bbolt (default) or MongoDB for persistent storage

## build.sh 的完整构建流水线

```mermaid
flowchart TD
    BUILD_SCRIPT["bash build.sh <command>"] --> CMD_SWITCH{Command}

    CMD_SWITCH -->|"build (默认)"| BUILD_FLOW
    CMD_SWITCH -->|"build-debug"| DEBUG_FLOW
    CMD_SWITCH -->|"cross"| CROSS_FLOW
    CMD_SWITCH -->|"dep"| DEP_FLOW
    CMD_SWITCH -->|"lint"| LINT_FLOW
    CMD_SWITCH -->|"test"| TEST_FLOW
    CMD_SWITCH -->|"clean"| CLEAN_FLOW
    CMD_SWITCH -->|"serve"| SERVE_FLOW
    CMD_SWITCH -->|"version"| VERSION_FLOW

    subgraph "构建流水线 (build)"
        BUILD_FLOW --> CHECK[检查 Go/Git 环境]
        CHECK --> VERSION_GEN[生成版本号<br/>YYYYMMDDSUFFIX-HASH]
        VERSION_GEN --> GO_BUILD["go build -ldflags<br/>-s -w -X version.Version=..."]
        GO_BUILD --> BINARIES["生成 asika + asikad"]
        BINARIES --> STRIP["strip 去除调试符号(可选)"]
        STRIP --> DONE_BUILD[构建完成]
    end

    subgraph "调试构建 (build-debug)"
        DEBUG_FLOW --> VERSION_GEN2[生成版本号]
        VERSION_GEN2 --> GO_BUILD_DEBUG["go build -ldflags<br/>保留调试符号"]
        GO_BUILD_DEBUG --> DONE_DEBUG[生成带符号的二进制]
    end

    subgraph "交叉编译 (cross)"
        CROSS_FLOW --> MATRIX[平台矩阵]
        MATRIX --> LINUX_AMD["linux/amd64<br/>GOOS=linux GOARCH=amd64"]
        MATRIX --> LINUX_ARM["linux/arm64<br/>GOOS=linux GOARCH=arm64"]
        MATRIX --> DARWIN_AMD["darwin/amd64<br/>GOOS=darwin GOARCH=amd64"]
        MATRIX --> DARWIN_ARM["darwin/arm64<br/>GOOS=darwin GOARCH=arm64"]
        MATRIX --> WIN_AMD["windows/amd64<br/>GOOS=windows GOARCH=amd64"]
        LINUX_AMD --> CROSS_BUILD["并行交叉编译"]
        LINUX_ARM --> CROSS_BUILD
        DARWIN_AMD --> CROSS_BUILD
        DARWIN_ARM --> CROSS_BUILD
        WIN_AMD --> CROSS_BUILD
        CROSS_BUILD --> PACKAGE[打包到 dist/ 目录]
    end

    subgraph "依赖管理 (dep)"
        DEP_FLOW --> GO_MOD_DOWN["go mod download"]
        GO_MOD_DOWN --> GO_MOD_TIDY["go mod tidy"]
        GO_MOD_TIDY --> GO_MOD_VERIFY["go mod verify"]
    end

    subgraph "代码检查 (lint)"
        LINT_FLOW --> GO_FMT["go fmt ./..."]
        GO_FMT --> GO_VET["go vet ./..."]
    end

    subgraph "测试 (test)"
        TEST_FLOW --> LINT_FLOW
        LINT_FLOW --> GO_TEST["go test ./..."]
    end

    subgraph "清理 (clean)"
        CLEAN_FLOW --> RM_BIN["rm -f asika asikad"]
        RM_BIN --> RM_DIST["rm -rf dist/"]
    end

    subgraph "启动服务 (serve)"
        SERVE_FLOW --> BUILD_FLOW
        BUILD_FLOW --> START_DAEMON["./asikad --config config.toml &"]
    end
```

build.sh 脚本遵循 shell 脚本的最佳实践：
- `set -euo pipefail` — 严格模式：任何错误立即退出，未定义变量视为错误
- 彩色输出 — 使用 `RED`、`GREEN`、`YELLOW`、`CYAN` 等 ANSI 颜色
- 错误处理 — 关键步骤失败时显示错误信息并退出
- 辅助函数 — `error()`, `info()`, `success()`, `warn()`, `SU()` 等统一的输出函数
- 环境检查 — `check_go()` 和 `check_git()` 确保构建环境就绪

## GitHub Actions 6 个 Jobs 的依赖关系

```mermaid
sequenceDiagram
    participant TAG as Git Tag: v*
    participant BUILD as build
    participant DEB as package-deb
    participant PKG as package-pkg
    participant INNO as package-inno
    participant DOCKER as package-docker
    participant RELEASE as release

    TAG->>BUILD: 触发 workflow
    Note over BUILD: 运行在 ubuntu-latest
    Note over BUILD: 交叉编译 5 个平台二进制
    BUILD->>BUILD: 输出 version
    BUILD->>DEB: 上传二进制 artifacts
    BUILD->>PKG: 上传二进制 artifacts
    BUILD->>INNO: 上传二进制 artifacts
    BUILD->>DOCKER: 上传二进制 artifacts

    Note over DEB: 运行在 ubuntu-latest
    DEB->>DEB: 下载 build 的 artifacts
    DEB->>DEB: 检出 AsikaProject/pack
    DEB->>DEB: 运行 package-deb.sh
    DEB-->>RELEASE: 上传 .deb 包

    Note over PKG: 运行在 macos-latest
    PKG->>PKG: 下载 build 的 artifacts
    PKG->>PKG: 检出 AsikaProject/pack
    PKG->>PKG: 运行 package-pkg.sh
    PKG-->>RELEASE: 上传 .pkg 包

    Note over INNO: 运行在 windows-latest
    INNO->>INNO: 下载 build 的 artifacts
    INNO->>INNO: 检出 AsikaProject/pack
    INNO->>INNO: 运行 package-inno.sh
    INNO-->>RELEASE: 上传 -setup.exe

    Note over DOCKER: 运行在 ubuntu-latest
    DOCKER->>DOCKER: 下载 build 的 artifacts
    DOCKER->>DOCKER: 检出 AsikaProject/pack
    DOCKER->>DOCKER: 运行 package-docker.sh
    DOCKER-->>RELEASE: 推送 Docker 镜像

    Note over RELEASE: 运行在 ubuntu-latest
    RELEASE->>RELEASE: 聚合所有 artifacts
    RELEASE->>RELEASE: 下载 ChangeLog.md
    RELEASE->>RELEASE: 生成 SHA256 校验和
    RELEASE->>RELEASE: 创建 GitHub Release
    RELEASE-->>GITHUB: Release 包含所有安装包
```

整个 CI 流程的关键特点：
1. **串行依赖**：build 是其他 4 个 packaging job 的前置依赖
2. **并行打包**：4 个 packaging job 互不依赖，可并行执行
3. **最终聚合**：release job 等待所有 packaging job 完成后收集制品
4. **多平台并行构建**：build job 内部通过 for 循环并行编译 5 个平台

## 交叉编译的 5 平台架构

```mermaid
flowchart TD
    BUILD_JOB[GitHub Actions: build job] --> SETUP_GO[Setup Go 1.25.0]
    SETUP_GO --> GET_VERSION[生成版本号]
    GET_VERSION --> FOR_MATRIX["for 循环:<br/>GOOS in linux,darwin,windows<br/>GOARCH in amd64,arm64"]
    FOR_MATRIX --> FILTER[过滤无效组合]

    FILTER --> LINUX_AMD64["linux/amd64<br/>GOOS=linux GOARCH=amd64<br/>输出: asikad-linux-amd64"]
    FILTER --> LINUX_ARM64["linux/arm64<br/>GOOS=linux GOARCH=arm64<br/>输出: asikad-linux-arm64"]
    FILTER --> DARWIN_AMD64["darwin/amd64<br/>GOOS=darwin GOARCH=amd64<br/>输出: asikad-darwin-amd64"]
    FILTER --> DARWIN_ARM64["darwin/arm64<br/>GOOS=darwin GOARCH=arm64<br/>输出: asikad-darwin-arm64"]
    FILTER --> WIN_AMD64["windows/amd64<br/>GOOS=windows GOARCH=amd64<br/>输出: asikad-windows-amd64.exe<br/>注意: 跳过 windows/arm64"]

    LINUX_AMD64 --> COMPILE["go build 交叉编译<br/>-ldflags 注入版本号"]
    LINUX_ARM64 --> COMPILE
    DARWIN_AMD64 --> COMPILE
    DARWIN_ARM64 --> COMPILE
    WIN_AMD64 --> COMPILE

    COMPILE --> UPLOAD_ARTIFACTS["上传所有二进制为 workflow artifacts"]

    subgraph "生成的文件"
        A1[asikad-linux-amd64]
        A2[asika-linux-amd64]
        A3[asikad-linux-arm64]
        A4[asika-linux-arm64]
        A5[asikad-darwin-amd64]
        A6[asika-darwin-amd64]
        A7[asikad-darwin-arm64]
        A8[asika-darwin-arm64]
        A9[asikad-windows-amd64.exe]
        A10[asika-windows-amd64.exe]
    end

    UPLOAD_ARTIFACTS --> A1
    UPLOAD_ARTIFACTS --> A2
    UPLOAD_ARTIFACTS --> A3
    UPLOAD_ARTIFACTS --> A4
    UPLOAD_ARTIFACTS --> A5
    UPLOAD_ARTIFACTS --> A6
    UPLOAD_ARTIFACTS --> A7
    UPLOAD_ARTIFACTS --> A8
    UPLOAD_ARTIFACTS --> A9
    UPLOAD_ARTIFACTS --> A10
```

交叉编译的关键参数：
- `LDFLAGS="-s -w -X 'asika/common/version.Version=$TAG'"` — 注入版本号并去除调试信息
- 跳过组合：`windows/arm64`（共 2×3−1 = 5 个有效组合）
- 每个平台生成两个二进制：`asika`（CLI）+ `asikad`（Daemon）
- 输出目录结构：`dist/asika-{os}-{arch}/`（tar.gz 压缩后上传）

## Linux 发行版打包结构详细说明

每个 Linux 平台编译的二进制被压缩为 `asika-linux-{arch}.tar.gz`，解压后包含以下文件：

```
asika-linux-amd64/
├── asikad              # Daemon 二进制（主程序）
├── asika               # CLI 二进制（管理工具）
├── asikad.service      # systemd 服务单元文件
├── asikad.openrc       # OpenRC 初始化脚本（Alpine）
├── asika.1             # CLI 的 man 手册页
├── asikad.1            # Daemon 的 man 手册页
├── asika.html          # CLI 的 HTML 文档
└── asikad.html         # Daemon 的 HTML 文档
```

**systemd 服务** (`asikad.service`) 使得 asikad 可以作为系统服务管理：

```ini
[Unit]
Description=Asika Daemon
After=network.target

[Service]
ExecStart=/usr/bin/asikad --config /etc/asika/config.toml
Restart=on-failure
RestartSec=5s

[Install]
WantedBy=multi-user.target
```

## Docker 镜像构建

Asika 的 Docker 镜像构建在 release pipeline 中由 `package-docker` job 完成：

1. 从 build job 下载 `asikad-linux-amd64` 二进制
2. 使用 Dockerfile 构建镜像（FROM alpine 或 scratch）
3. 推送到 Docker Hub `asikaproject/asika`

Docker 镜像的特点：
- 基于 Alpine Linux 或 scratch（最小基础镜像）
- 无 CGO 依赖，最大可移植性
- 公开 Docker Hub 仓库：`asikaproject/asika`
- 版本标签：`latest` + 具体版本号

## 本地开发环境搭建

完整的本地开发流程：

```bash
# 1. 克隆仓库
git clone https://github.com/AsikaProject/asika.git
cd asika

# 2. 安装 Go 1.25.0+
# 推荐从 https://go.dev/dl/ 下载

# 3. 下载依赖
go mod download

# 4. 构建
bash build.sh build

# 5. 运行测试
bash build.sh test

# 6. 配置
# 创建 config.toml（可通过 /wizard 页面生成）

# 7. 启动 daemon
sudo ./asikad --config /path/to/config.toml

# 8. 使用 CLI
./asika --help
```

## Go Version Requirements

The project requires Go 1.25.0 or later. Key language features used:
- `//go:embed` for embedding templates and locales (Go 1.16+)
- `slog` for structured logging (Go 1.21+)
- `maps`, `slices` standard library packages
- Generic `sync.Map` typed equivalents
