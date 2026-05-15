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

## Go Version Requirements

The project requires Go 1.25.0 or later. Key language features used:
- `//go:embed` for embedding templates and locales (Go 1.16+)
- `slog` for structured logging (Go 1.21+)
- `maps`, `slices` standard library packages
- Generic `sync.Map` typed equivalents
