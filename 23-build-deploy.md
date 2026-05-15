# Build & Deploy

## Build Script (`build.sh`)

| Command       | Description                              |
|---------------|------------------------------------------|
| `build`       | Build asika + asikad (stripped)          |
| `build_debug` | Build with debug symbols preserved       |
| `dep`         | Download + tidy dependencies             |
| `lint`        | Run `go fmt` + `go vet`                  |
| `test`        | Run all tests                            |
| `clean`       | Remove build artifacts                   |
| `distclean`   | Clean + remove Go build cache            |
| `serve`       | Start asikad daemon (nohup)              |
| `stop`        | Kill asikad                              |
| `version`     | Show Go version, git info, binary info   |
| `cross_build` | Cross-compile for all target platforms   |

## Cross-compilation (5 platforms)

```
linux:amd64   linux:arm64
darwin:amd64  darwin:arm64
windows:amd64
```

Uses `CGO_ENABLED=0`. Output to `dist/` directory.

## Version Format

```
YYYYMMDD[SUFFIX][-HASH]
```

Suffixes: `HF` (hotfix), `CVE` (security), `DEV` (beta), `DEP` (dependency), `REL` (release).

Version injected via `-ldflags` into `asika/common/version.Version`.

## go.mod Dependencies

| Package | Purpose |
|---------|---------|
| `go.etcd.io/bbolt` | Embedded key-value DB |
| `github.com/gin-gonic/gin` | HTTP framework |
| `github.com/robfig/cron/v3` | Report scheduling |
| `github.com/spf13/cobra` | CLI framework |
| `github.com/golang-jwt/jwt/v5` | JWT auth |
| `github.com/BurntSushi/toml` | TOML config |
| `gopkg.in/telebot.v3` | Telegram bot |
| `github.com/bwmarrin/discordgo` | Discord bot |
| `github.com/slack-go/slack` | Slack bot |
| `github.com/larksuite/oapi-sdk-go/v3` | Feishu bot |
| `github.com/google/go-github/v69` | GitHub client |
| `gitlab.com/gitlab-org/api/client-go` | GitLab client |
| `code.gitea.io/sdk/gitea` | Gitea client |
| `github.com/andygrunwald/go-gerrit` | Gerrit client |
| `github.com/ktrysmt/go-bitbucket` | Bitbucket client |
| `go.mongodb.org/mongo-driver/v2` | MongoDB driver |
| `github.com/go-git/go-git/v5` | Git operations |
| `github.com/wneessen/go-mail` | SMTP notifier |
| `golang.org/x/crypto` | Crypto utils |
| `golang.org/x/oauth2` | OAuth2 |

## GitHub Actions (`release.yml`)

Trigger: push tags `v*`. 6 job stages:

1. **build** — Cross-compile asikad (linux/darwin/windows × amd64/arm64, no win+arm64) + asika (linux/darwin × amd64/arm64, windows × amd64). Package tarballs, generate SHA256 checksums. Go 1.25.
2. **package-deb** — DEB packages (amd64, arm64)
3. **package-pkg** — macOS PKG (amd64, arm64)
4. **package-inno** — Windows Inno Setup installer
5. **package-docker** — Docker image (`asikaproject/asika`)
6. **release** — Assembles all artifacts + ChangeLog.md, creates GitHub Release
