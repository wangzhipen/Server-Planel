package aitools

// One-click install of a language server from the code editor: a command
// run in an editor terminal that uses whatever installer the machine has
// and, when a global install is not allowed, installs for the user instead
// (the server lookup also searches ~/go/bin, ~/.local/bin, ~/.cargo/bin and
// ~/.npm-global/bin). On a server the command is one POSIX line in a
// subshell, so a failure cannot close the terminal; on the person's computer
// it is a plain command that Git Bash and PowerShell both run. Empty when
// there is no one-step install (Java).

const (
	setupNeedNpm = `command -v npm >/dev/null 2>&1 || { echo "没有找到 npm：先安装 Node.js，再点一次安装"; exit 1; }`
	setupSudo    = `S=""; [ "$(id -u)" = 0 ] || S=sudo`
)

func setupNpm(packages string) string {
	return setupNeedNpm + `; npm install -g ` + packages + ` || { echo "全局安装没有权限，改为装到 ~/.npm-global"; npm install -g --prefix "$HOME/.npm-global" ` + packages + `; }`
}

var lspSetups = map[string]string{
	"go": `if command -v go >/dev/null 2>&1; then G=go; elif [ -x /usr/local/go/bin/go ]; then G=/usr/local/go/bin/go; else echo "没有找到 Go：先安装 Go，再点一次安装"; exit 1; fi; ` +
		`[ "$("$G" env GOPROXY)" = "https://proxy.golang.org,direct" ] && export GOPROXY="https://proxy.golang.org|https://goproxy.cn|direct"; ` +
		`"$G" install golang.org/x/tools/gopls@latest`,
	"typescript": setupNpm("typescript-language-server typescript"),
	"python": `if python3 -m pip --version >/dev/null 2>&1; then python3 -m pip install --user basedpyright || python3 -m pip install --user --break-system-packages basedpyright; ` +
		`elif command -v npm >/dev/null 2>&1; then npm install -g pyright || npm install -g --prefix "$HOME/.npm-global" pyright; ` +
		`else echo "没有找到 pip 或 npm：先安装 python3-pip 或 Node.js，再点一次安装"; exit 1; fi`,
	"rust": `R=$(command -v rustup 2>/dev/null || echo "$HOME/.cargo/bin/rustup"); [ -x "$R" ] || { echo "没有找到 rustup：先安装 Rust（https://rustup.rs），再点一次安装"; exit 1; }; "$R" component add rust-analyzer`,
	"c": setupSudo + `; if command -v apt-get >/dev/null 2>&1; then $S apt-get install -y clangd; ` +
		`elif command -v dnf >/dev/null 2>&1; then $S dnf install -y clang-tools-extra; ` +
		`elif command -v yum >/dev/null 2>&1; then $S yum install -y clang-tools-extra; ` +
		`elif command -v apk >/dev/null 2>&1; then $S apk add clang-extra-tools; ` +
		`else echo "不认识这台机器的包管理器，请手动安装 clangd"; exit 1; fi`,
	"php": setupNpm("intelephense"),
}

var lspSetupsWindows = map[string]string{
	"go":         "go install golang.org/x/tools/gopls@latest",
	"typescript": "npm install -g typescript-language-server typescript",
	"python":     "npm install -g pyright",
	"rust":       "rustup component add rust-analyzer",
	"c":          "winget install -e --id LLVM.LLVM",
	"php":        "npm install -g intelephense",
}

// lspSetup is the install command for a language, for a server (POSIX) or
// for the person's computer (windows).
func lspSetup(lang string, windows bool) string {
	if windows {
		return lspSetupsWindows[lang]
	}
	script := lspSetups[lang]
	if script == "" {
		return ""
	}
	return "( " + script + " ) && echo " + shQuote("✓ "+lspDisplayName[lang]+" 语言服务器已装好，编辑器会自动启用 / installed; the editor turns it on by itself")
}

var lspDisplayName = map[string]string{"go": "Go", "typescript": "TypeScript", "python": "Python", "rust": "Rust", "c": "C/C++", "php": "PHP"}
