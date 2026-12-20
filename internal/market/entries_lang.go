package market

import "regexp"

var amdArm = []string{"amd64", "arm64"}

// apacheSelect downloads from the Aliyun Apache mirror (current releases),
// then Apache's CDN and archive (older releases), and verifies the SHA-512
// Apache publishes next to every artifact.
func apacheSelect(path, format string) string {
	return `URLS="https://mirrors.aliyun.com/apache/` + path + ` https://dlcdn.apache.org/` + path + ` https://archive.apache.org/dist/` + path + `"
SUMS="https://dlcdn.apache.org/` + path + `.sha512 https://downloads.apache.org/` + path + `.sha512 https://archive.apache.org/dist/` + path + `.sha512"
SUMKIND=file; FORMAT=` + format + `; STRIP=1`
}

var apacheSources = []string{"mirrors.aliyun.com", "dlcdn.apache.org"}

var languageEntries = []Entry{
	{
		ID: "nodejs", Name: "Node.js", Category: "language", Kind: KindBinary, Website: "https://nodejs.org/",
		Summary:   "JavaScript 运行时，自带 npm 并预置 npmmirror 镜像源；CentOS 7 等 glibc 2.17 系统自动选用兼容构建。",
		SummaryEn: "JavaScript runtime with npm and the npmmirror registry; glibc 2.17 systems get the compatible build automatically.",
		Sources:   []string{"registry.npmmirror.com"}, Verified: "SHASUMS256.txt", Req: Req{Arch: amdArm, MinDiskMB: 300},
		Lines: []Line{
			{ID: "16", Label: "16 (EOL)", EOL: true, Req: Req{MinGlibc: "2.28", Glibc217: true}, Fallback: []string{"16.20.2"}},
			{ID: "18", Label: "18 (EOL)", EOL: true, Req: Req{MinGlibc: "2.28", Glibc217: true}, Fallback: []string{"18.20.8", "18.20.4"}},
			{ID: "20", LTS: true, Req: Req{MinGlibc: "2.28", Glibc217: true}, Fallback: []string{"20.19.5", "20.18.3"}},
			{ID: "22", LTS: true, Req: Req{MinGlibc: "2.28", Glibc217: true}, Fallback: []string{"22.21.0", "22.14.0"}},
			{ID: "24", LTS: true, Req: Req{MinGlibc: "2.28"}, Fallback: []string{"24.11.0"}},
			{ID: "26", Req: Req{MinGlibc: "2.28"}, Fallback: []string{"26.11.1"}},
		},
		discover: discovery{URL: "https://registry.npmmirror.com/-/binary/node/index.json", Pattern: `"version":"v(\d+\.\d+\.\d+)"`, Keep: 3},
		recipe: recipe{
			Select: `if [ "$NX" = x64 ] && ! ver_ge "${GLIBC:-0}" 2.28; then
  case "$LINE" in 16|18|20|22) ;; *) fail "Node.js $LINE 需要 glibc >= 2.28（当前 $GLIBC） / Node.js $LINE requires glibc >= 2.28 (found $GLIBC)";; esac
  info "glibc $GLIBC < 2.28: using the glibc 2.17 build from node-unofficial-builds"
  B=https://registry.npmmirror.com/-/binary/node-unofficial-builds/v$V; FILE=node-v$V-linux-x64-glibc-217.tar.xz
else
  B=https://registry.npmmirror.com/-/binary/node/v$V; FILE=node-v$V-linux-$NX.tar.xz
fi
URLS="$B/$FILE"; SUMS="$B/SHASUMS256.txt"; SUMKIND=sums; FORMAT=txz; STRIP=1`,
			Post:    `"$PREFIX/bin/node" "$PREFIX/lib/node_modules/npm/bin/npm-cli.js" config set registry https://registry.npmmirror.com --global >/dev/null 2>&1 && info "npm registry: https://registry.npmmirror.com"`,
			Bins:    []string{"bin/node", "bin/npm", "bin/npx", "bin/corepack"},
			Profile: []string{`export PATH="` + AppsRoot + `/nodejs/current/bin:$PATH"`},
			Version: `"$PREFIX/bin/node" -v`,
			Results: []string{`result config "$PREFIX/etc/npmrc"`},
		},
	},
	{
		ID: "python", Name: "Python", Category: "language", Kind: KindBinary, Website: "https://www.python.org/",
		Summary:   "独立构建的 CPython（python-build-standalone），多版本共存，不影响系统 Python；已配置阿里云 PyPI 镜像。",
		SummaryEn: "Standalone CPython builds that coexist without touching the system Python; pip uses the Aliyun PyPI mirror.",
		Sources:   []string{"registry.npmmirror.com"}, Verified: "SHA256SUMS", Req: Req{Arch: amdArm, MinGlibc: "2.17", MinDiskMB: 300},
		versionRE: regexp.MustCompile(`^3\.\d+\.\d+\+\d{8}$`),
		Lines: []Line{
			{ID: "3.9", EOL: true, Fallback: []string{"3.9.21+20250212"}},
			{ID: "3.10", Fallback: []string{"3.10.22+20261009"}},
			{ID: "3.11", Fallback: []string{"3.11.17+20261009"}},
			{ID: "3.12", LTS: true, Fallback: []string{"3.12.15+20261009"}},
			{ID: "3.13", Fallback: []string{"3.13.16+20261009"}},
			{ID: "3.14", Fallback: []string{"3.14.8+20261009"}},
		},
		discover: discovery{Dir: "https://registry.npmmirror.com/-/binary/python-build-standalone/", DirPattern: `"(\d{8})/"`, Pattern: `cpython-(3\.\d+\.\d+\+\d{8})-x86_64-unknown-linux-gnu-install_only\.tar\.gz`, Keep: 1},
		recipe: recipe{
			Select: `D=${V#*+}; B=https://registry.npmmirror.com/-/binary/python-build-standalone/$D
FILE=cpython-$V-$M-unknown-linux-gnu-install_only.tar.gz; URLS="$B/$FILE"; SUMS="$B/SHA256SUMS"; SUMKIND=sums; FORMAT=tgz; STRIP=1`,
			Post: `"$PREFIX/bin/python3" -m pip config --site set global.index-url https://mirrors.aliyun.com/pypi/simple/ >/dev/null 2>&1 && info "pip index: https://mirrors.aliyun.com/pypi/simple/"
ln -sfn "$PREFIX/bin/python$LINE" "/usr/local/bin/python$LINE"; ln -sfn "$PREFIX/bin/pip$LINE" "/usr/local/bin/pip$LINE"
info "linked /usr/local/bin/python$LINE and pip$LINE (the system python3 is unchanged)"`,
			Version: `"$PREFIX/bin/python3" -V`,
			Results: []string{`result bin "/usr/local/bin/python$LINE"`, `result note "多版本共存：python$LINE / pip$LINE；虚拟环境：python$LINE -m venv <目录>"`, `result noteEn "Coexisting versions: python$LINE / pip$LINE; venv: python$LINE -m venv <dir>"`},
		},
	},
	{
		ID: "go", Name: "Go", Category: "language", Kind: KindBinary, Website: "https://go.dev/",
		Summary:   "Go 官方工具链，GOPROXY 预置为 goproxy.cn。",
		SummaryEn: "Official Go toolchain with GOPROXY set to goproxy.cn.",
		Sources:   []string{"mirrors.aliyun.com", "golang.google.cn"}, Verified: "go.dev JSON (sha256)", Req: Req{Arch: amdArm, MinKernel: "3.2", MinDiskMB: 600},
		Lines: []Line{
			{ID: "1.21", EOL: true, Fallback: []string{"1.21.13"}},
			{ID: "1.22", EOL: true, Fallback: []string{"1.22.12"}},
			{ID: "1.23", Fallback: []string{"1.23.7", "1.23.6"}},
			{ID: "1.24", LTS: true, Fallback: []string{"1.24.9", "1.24.1"}},
			{ID: "1.25", Fallback: []string{"1.25.14"}},
		},
		discover: discovery{URL: "https://golang.google.cn/dl/?mode=json&include=all", Pattern: `"version":\s*"go(\d+\.\d+(?:\.\d+)?)"`, Keep: 3, AutoLine: 2, MaxLines: 3},
		recipe: recipe{
			Select:  `FILE=go$V.linux-$A.tar.gz; URLS="https://mirrors.aliyun.com/golang/$FILE https://golang.google.cn/dl/$FILE"; SUMKIND=go; FORMAT=tgz; STRIP=1`,
			Bins:    []string{"bin/go", "bin/gofmt"},
			Profile: []string{`export GOPROXY=https://goproxy.cn,direct`},
			Version: `"$PREFIX/bin/go" version`,
		},
	},
	{
		ID: "jdk", Name: "OpenJDK (Temurin)", Category: "language", Kind: KindBinary, Website: "https://adoptium.net/",
		Summary:   "Eclipse Temurin JDK 长期支持版本；最后安装的版本成为默认 java，Tomcat/Kafka 等会自动选用满足要求的 JDK。",
		SummaryEn: "Eclipse Temurin LTS JDKs; the last one installed becomes the default java, and Java apps pick a JDK that meets their requirement.",
		Sources:   []string{"mirrors.tuna.tsinghua.edu.cn", "mirrors.nju.edu.cn", "mirrors.huaweicloud.com", "api.adoptium.net"}, Verified: "Adoptium API (sha256)", Req: Req{Arch: amdArm, MinGlibc: "2.17", MinDiskMB: 400},
		Lines: []Line{
			{ID: "8", LTS: true, Fallback: []string{"8u504b01"}},
			{ID: "11", LTS: true, Fallback: []string{"11.0.26_4"}},
			{ID: "17", LTS: true, Fallback: []string{"17.0.20.1_1"}},
			{ID: "21", LTS: true, Fallback: []string{"21.0.12.1_1"}},
			{ID: "25", LTS: true, Fallback: []string{"25.0.0_36"}},
		},
		discover: discovery{URL: "https://mirrors.tuna.tsinghua.edu.cn/Adoptium/$LINE/jdk/x64/linux/", PerLine: true, Pattern: `OpenJDK\d+U-jdk_x64_linux_hotspot_([0-9][0-9a-z._]*?)\.tar\.gz`, Keep: 2},
		recipe: recipe{
			Select:  `FILE="OpenJDK${LINE}U-jdk_${JX}_linux_hotspot_$V.tar.gz"; URLS="https://mirrors.tuna.tsinghua.edu.cn/Adoptium/$LINE/jdk/$JX/linux/$FILE https://mirrors.nju.edu.cn/adoptium/$LINE/jdk/$JX/linux/$FILE https://mirrors.huaweicloud.com/adoptium/$LINE/jdk/$JX/linux/$FILE"; SUMKIND=adoptium; FORMAT=tgz; STRIP=1`,
			Bins:    []string{"bin/java", "bin/javac", "bin/jar", "bin/keytool"},
			Profile: []string{`export JAVA_HOME="` + AppsRoot + `/jdk/current"`},
			Version: `"$PREFIX/bin/java" -version 2>&1 | head -n1`,
			Results: []string{`result env "JAVA_HOME=$PREFIX"`},
		},
	},
	{
		ID: "maven", Name: "Apache Maven", Category: "language", Kind: KindBinary, Website: "https://maven.apache.org/",
		Summary: "Java 项目构建工具，预置阿里云 Maven 仓库镜像。", SummaryEn: "Java build tool with the Aliyun Maven repository mirror.",
		Sources: apacheSources, Verified: "Apache SHA-512", Req: Req{Java: 8, MinDiskMB: 50},
		Lines: []Line{
			{ID: "3.8", Fallback: []string{"3.8.8"}},
			{ID: "3.9", Fallback: []string{"3.9.16", "3.9.9"}},
		},
		discover: discovery{URL: "https://mirrors.aliyun.com/apache/maven/maven-3/", Pattern: `"(3\.\d+\.\d+)/"`, Keep: 2, AutoLine: 2, MaxLines: 2, MinLine: "3.8"},
		recipe: recipe{
			Select:  apacheSelect("maven/maven-3/$V/binaries/apache-maven-$V-bin.tar.gz", "tgz"),
			Post:    `sed -i 's#</mirrors>#  <mirror><id>aliyunmaven</id><mirrorOf>*</mirrorOf><name>Aliyun</name><url>https://maven.aliyun.com/repository/public</url></mirror>\n  </mirrors>#' "$PREFIX/conf/settings.xml" && info "Maven mirror: https://maven.aliyun.com/repository/public"`,
			Bins:    []string{"bin/mvn"},
			Version: `JAVA_HOME="$JAVA_HOME" "$PREFIX/bin/mvn" -v 2>/dev/null | head -n1`,
			Results: []string{`result config "$PREFIX/conf/settings.xml"`},
		},
	},
	{
		ID: "gradle", Name: "Gradle", Category: "language", Kind: KindBinary, Website: "https://gradle.org/",
		Summary: "JVM 项目构建工具。", SummaryEn: "Build tool for JVM projects.",
		Sources: []string{"mirrors.cloud.tencent.com"}, Verified: "Gradle SHA-256", Req: Req{MinDiskMB: 200},
		Lines: []Line{
			{ID: "7", EOL: true, Req: Req{Java: 8}, Fallback: []string{"7.6.4"}},
			{ID: "8", Req: Req{Java: 8}, Fallback: []string{"8.13", "8.12.1"}},
			{ID: "9", Req: Req{Java: 17}, Fallback: []string{"9.8.1"}},
		},
		discover: discovery{URL: "https://mirrors.cloud.tencent.com/gradle/", Pattern: `gradle-(\d+\.\d+(?:\.\d+)?)-bin\.zip"`, Keep: 3, AutoLine: 1, MaxLines: 3, MinLine: "7"},
		recipe: recipe{
			Select:  `FILE=gradle-$V-bin.zip; URLS="https://mirrors.cloud.tencent.com/gradle/$FILE https://services.gradle.org/distributions/$FILE"; SUMS="https://services.gradle.org/distributions/$FILE.sha256 https://mirrors.cloud.tencent.com/gradle/$FILE.sha256"; SUMKIND=file; FORMAT=zip; STRIP=1`,
			Bins:    []string{"bin/gradle"},
			Version: `JAVA_HOME="$JAVA_HOME" "$PREFIX/bin/gradle" -v 2>/dev/null | grep -m1 Gradle`,
		},
	},
	{
		ID: "bun", Name: "Bun", Category: "language", Kind: KindBinary, Website: "https://bun.sh/",
		Summary: "高性能 JavaScript/TypeScript 运行时与包管理器（需要 Linux 内核 5.1+）。", SummaryEn: "Fast JavaScript/TypeScript runtime and package manager (needs Linux 5.1+).",
		Sources: []string{"registry.npmmirror.com"}, Verified: "SHASUMS256.txt", Req: Req{Arch: amdArm, MinKernel: "5.1", MinDiskMB: 150},
		Lines:    []Line{{ID: "1", Fallback: []string{"1.4.3"}}},
		discover: discovery{URL: "https://registry.npmmirror.com/-/binary/bun/", Pattern: `bun-v(\d+\.\d+\.\d+)/`, Keep: 3, AutoLine: 1, MaxLines: 2, MinLine: "1"},
		recipe: recipe{
			Select: `case "$NX" in x64) BX=x64;; *) BX=aarch64;; esac
B=https://registry.npmmirror.com/-/binary/bun/bun-v$V; FILE=bun-linux-$BX.zip; URLS="$B/$FILE"; SUMS="$B/SHASUMS256.txt"; SUMKIND=sums; FORMAT=zip; STRIP=1`,
			Bins:    []string{"bun"},
			Version: `"$PREFIX/bun" --version`,
		},
	},
	{
		ID: "deno", Name: "Deno", Category: "language", Kind: KindBinary, Website: "https://deno.com/",
		Summary: "安全的 JavaScript/TypeScript 运行时。", SummaryEn: "Secure JavaScript/TypeScript runtime.",
		Sources: []string{"registry.npmmirror.com"}, Verified: "sha256sum", Req: Req{Arch: amdArm, MinDiskMB: 200},
		Lines: []Line{
			{ID: "1", EOL: true, Fallback: []string{"1.46.3"}},
			{ID: "2", Fallback: []string{"2.9.7", "2.2.4"}},
		},
		discover: discovery{URL: "https://registry.npmmirror.com/-/binary/deno/", Pattern: `"v(\d+\.\d+\.\d+)/"`, Keep: 3, AutoLine: 1, MaxLines: 2, MinLine: "1"},
		recipe: recipe{
			Select:  `B=https://registry.npmmirror.com/-/binary/deno/v$V; FILE=deno-$M-unknown-linux-gnu.zip; URLS="$B/$FILE"; SUMS="$B/$FILE.sha256sum"; SUMKIND=file; FORMAT=zip; STRIP=0`,
			Bins:    []string{"deno"},
			Version: `"$PREFIX/deno" --version | head -n1`,
		},
	},
	{
		ID: "rust", Name: "Rust", Category: "language", Kind: KindInstaller, Website: "https://www.rust-lang.org/",
		Summary: "rustup 安装的 Rust 稳定版工具链，使用 rsproxy.cn 镜像（含 crates.io 稀疏索引）。", SummaryEn: "Stable Rust via rustup using the rsproxy.cn mirror, including the sparse crates.io index.",
		Sources: []string{"rsproxy.cn", "mirrors.ustc.edu.cn"}, Verified: "none", Req: Req{Arch: amdArm, MinGlibc: "2.17", MinKernel: "3.2", MinDiskMB: 1200},
		Lines: []Line{{ID: "stable", Fallback: []string{"stable"}}},
		recipe: recipe{
			Deps: map[string]string{"rhel": "gcc", "debian": "gcc libc6-dev"},
			Install: `stage downloading
# rsproxy.cn first, the USTC mirror when it cannot be reached.
if fetch "$WORK/rustup-init.sh" https://rsproxy.cn/rustup-init.sh; then RS=https://rsproxy.cn; RU=https://rsproxy.cn/rustup; IDX=sparse+https://rsproxy.cn/index/
elif fetch "$WORK/rustup-init.sh" https://mirrors.ustc.edu.cn/rust-static/rustup/rustup-init.sh; then RS=https://mirrors.ustc.edu.cn/rust-static; RU=https://mirrors.ustc.edu.cn/rust-static/rustup; IDX=sparse+https://mirrors.ustc.edu.cn/crates.io-index/
else fail "下载 rustup 失败 / failed to download rustup"; fi
stage installing
export RUSTUP_DIST_SERVER=$RS RUSTUP_UPDATE_ROOT=$RU CARGO_HOME="$PREFIX/cargo" RUSTUP_HOME="$PREFIX/rustup"
quiet sh "$WORK/rustup-init.sh" -y --no-modify-path --profile minimal --default-toolchain stable`,
			Post: `cat > "$PREFIX/cargo/config.toml" <<SPEOF
[source.crates-io]
replace-with = 'mirror-sparse'
[source.mirror-sparse]
registry = "$IDX"
[net]
git-fetch-with-cli = true
SPEOF
for b in cargo rustc rustup rustfmt; do [ -x "$PREFIX/cargo/bin/$b" ] || continue
printf '#!/bin/sh\nexport RUSTUP_HOME="%s/rustup" CARGO_HOME="%s/cargo" RUSTUP_DIST_SERVER=%s RUSTUP_UPDATE_ROOT=%s\nexec "%s/cargo/bin/%s" "$@"\n' "$PREFIX" "$PREFIX" "$RS" "$RU" "$PREFIX" "$b" > "/usr/local/bin/$b"; chmod 755 "/usr/local/bin/$b"; done`,
			Version: `/usr/local/bin/rustc -V`,
			Results: []string{`result config "$PREFIX/cargo/config.toml"`, `result bin "/usr/local/bin/cargo"`},
		},
	},
	{
		ID: "dotnet", Name: ".NET SDK", Category: "language", Kind: KindInstaller, Website: "https://dotnet.microsoft.com/",
		Summary: "微软官方 .NET SDK（官方 dotnet-install 脚本按通道安装最新补丁）。", SummaryEn: "Microsoft .NET SDK installed per channel by the official dotnet-install script.",
		Sources: []string{"builds.dotnet.microsoft.com"}, Verified: "installer", Req: Req{Arch: amdArm, MinDiskMB: 900},
		Lines: []Line{
			{ID: "8.0", LTS: true, Req: Req{MinGlibc: "2.23"}, Fallback: []string{"8.0"}},
			{ID: "9.0", Req: Req{MinGlibc: "2.23"}, Fallback: []string{"9.0"}},
			{ID: "10.0", LTS: true, Req: Req{MinGlibc: "2.27"}, Fallback: []string{"10.0"}},
		},
		recipe: recipe{
			Deps: map[string]string{"rhel": "libicu bash", "debian": "libicu-dev bash"},
			Install: `stage downloading
fetch "$WORK/dotnet-install.sh" https://dot.net/v1/dotnet-install.sh https://builds.dotnet.microsoft.com/dotnet/scripts/v1/dotnet-install.sh || fail "下载 dotnet-install 失败 / failed to download dotnet-install"
stage installing
export DOTNET_CLI_TELEMETRY_OPTOUT=1
quiet bash "$WORK/dotnet-install.sh" --channel "$LINE" --install-dir "$PREFIX" --no-path`,
			Bins:    []string{"dotnet"},
			Profile: []string{`export DOTNET_ROOT="` + AppsRoot + `/dotnet/current" DOTNET_CLI_TELEMETRY_OPTOUT=1`},
			Version: `DOTNET_CLI_TELEMETRY_OPTOUT=1 "$PREFIX/dotnet" --version`,
		},
	},
	{
		ID: "php", Name: "PHP", Category: "language", Kind: KindPackage, Website: "https://www.php.net/",
		Summary:   "PHP CLI + FPM 与常用扩展；RHEL/CentOS 使用 Remi 仓库（清华镜像），Ubuntu 使用 ondrej PPA，多版本可共存。",
		SummaryEn: "PHP CLI + FPM with common extensions; Remi (TUNA mirror) on RHEL/CentOS and the ondrej PPA on Ubuntu; versions coexist.",
		Sources:   []string{"mirrors.tuna.tsinghua.edu.cn", "mirrors.aliyun.com"}, Verified: "repository GPG", Req: Req{Families: []string{"rhel", "ubuntu"}},
		Lines: []Line{
			{ID: "7.4", EOL: true, Fallback: []string{"7.4"}},
			{ID: "8.0", EOL: true, Fallback: []string{"8.0"}},
			{ID: "8.1", EOL: true, Fallback: []string{"8.1"}},
			{ID: "8.2", Fallback: []string{"8.2"}},
			{ID: "8.3", LTS: true, Fallback: []string{"8.3"}},
			{ID: "8.4", Req: Req{MinEL: 8}, Fallback: []string{"8.4"}},
		},
		recipe: recipe{
			Select: `LN=$(printf %s "$LINE" | tr -d .)`,
			Repo: `case "$FAMILY" in
rhel) enable_epel
  REMI=https://mirrors.tuna.tsinghua.edu.cn/remi; curl -fsI -m 8 "$REMI/enterprise/remi-release-${EL:-$ELV}.rpm" >/dev/null 2>&1 || REMI=https://mirrors.aliyun.com/remi; info "Remi mirror: $REMI"
  rpm -q remi-release >/dev/null 2>&1 || rpm -Uvh --quiet "$REMI/enterprise/remi-release-${EL:-$ELV}.rpm" || fail "无法安装 Remi 仓库 / cannot install the Remi repository"
  for f in /etc/yum.repos.d/remi*.repo; do sed -i -e "s|^#\{0,1\}baseurl=https\{0,1\}://rpms.remirepo.net|baseurl=$REMI|" -e 's|^mirrorlist=|#mirrorlist=|' "$f"; done ;;
debian) if [ "$OSID" = ubuntu ]; then pkg_install software-properties-common; add-apt-repository -y ppa:ondrej/php >/dev/null || fail "无法添加 ondrej/php PPA / cannot add the ondrej/php PPA"; fi ;;
esac`,
			Packages: map[string]string{
				"rhel":   "php${LN}-php-cli php${LN}-php-fpm php${LN}-php-common php${LN}-php-mysqlnd php${LN}-php-pgsql php${LN}-php-mbstring php${LN}-php-xml php${LN}-php-gd php${LN}-php-opcache php${LN}-php-pdo",
				"debian": "php$LINE-cli php$LINE-fpm php$LINE-mysql php$LINE-pgsql php$LINE-mbstring php$LINE-xml php$LINE-gd php$LINE-opcache php$LINE-curl",
			},
			Query: map[string]string{"rhel": "php${LN}-php-cli", "debian": "php$LINE-cli"},
			Units: []Unit{{ByFamily: map[string]string{"rhel": "php${LN}-php-fpm", "debian": "php$LINE-fpm"}}},
			Post: `if [ "$FAMILY" = rhel ]; then PORT=$(free_port 90$LN); sed -i "s#^listen = .*#listen = 127.0.0.1:$PORT#" "/etc/opt/remi/php$LN/php-fpm.d/www.conf"; ln -sfn "/opt/remi/php$LN/root/usr/bin/php" "/usr/local/bin/php$LN"; PHPBIN=/usr/local/bin/php$LN; PHPCONF=/etc/opt/remi/php$LN
else PHPBIN=/usr/bin/php$LINE; PHPCONF=/etc/php/$LINE; fi`,
			Port:    true,
			Version: `"$PHPBIN" -v | head -n1`,
			Results: []string{`result bin "$PHPBIN"`, `result config "$PHPCONF"`},
		},
	},
	{
		ID: "ruby", Name: "Ruby", Category: "language", Kind: KindSource, Website: "https://www.ruby-lang.org/",
		Summary: "从官方源码编译安装，gem 源预置为清华 RubyGems 镜像。", SummaryEn: "Built from official source; gems come from the TUNA RubyGems mirror.",
		Sources: []string{"cache.ruby-lang.org"}, Verified: "none", Req: Req{MinDiskMB: 1200, MinMemoryMB: 1024},
		Lines: []Line{
			{ID: "3.1", EOL: true, Fallback: []string{"3.1.6"}},
			{ID: "3.2", Fallback: []string{"3.2.11"}},
			{ID: "3.3", Fallback: []string{"3.3.12"}},
			{ID: "3.4", Fallback: []string{"3.4.11"}},
		},
		discover: discovery{URL: "https://cache.ruby-lang.org/pub/ruby/$LINE/", PerLine: true, Pattern: `ruby-(\d+\.\d+\.\d+)\.tar\.gz"`, Keep: 2},
		recipe: recipe{
			Select: `FILE=ruby-$V.tar.gz; URLS="https://mirrors.huaweicloud.com/ruby/ruby/$LINE/$FILE https://cache.ruby-lang.org/pub/ruby/$LINE/$FILE"; SUMKIND=none; FORMAT=tgz; STRIP=1`,
			Deps:   map[string]string{"rhel": "gcc make openssl-devel libyaml-devel readline-devel zlib-devel libffi-devel", "debian": "build-essential libssl-dev libyaml-dev libreadline-dev zlib1g-dev libffi-dev"},
			Build: `quiet ./configure --prefix="$PREFIX" --disable-install-doc
quiet make -j"$NPROC"
quiet make install`,
			Post: `"$PREFIX/bin/ruby" -ropenssl -e 1 2>/dev/null || warn "Ruby 未能编译 openssl 扩展（系统 OpenSSL $(openssl version 2>/dev/null | awk '{print $2}') 过旧），gem 通过 HTTPS 安装会失败 / the openssl extension was not built"
"$PREFIX/bin/gem" sources --add https://mirrors.tuna.tsinghua.edu.cn/rubygems/ --remove https://rubygems.org/ >/dev/null 2>&1 && info "gem source: https://mirrors.tuna.tsinghua.edu.cn/rubygems/"`,
			Bins:    []string{"bin/ruby", "bin/gem", "bin/irb", "bin/bundle"},
			Version: `"$PREFIX/bin/ruby" -v`,
		},
	},
	{
		ID: "zig", Name: "Zig", Category: "language", Kind: KindBinary, Website: "https://ziglang.org/",
		Summary: "现代系统级编程语言与零依赖 C/C++ 交叉编译工具链。", SummaryEn: "Modern systems programming language and zero-dependency C/C++ cross-compiler toolchain.",
		Sources: []string{"ziglang.org"}, Verified: "none", Req: Req{Arch: amdArm, MinDiskMB: 400},
		Lines: []Line{
			{ID: "0.12", EOL: true, Fallback: []string{"0.12.1"}},
			{ID: "0.13", Fallback: []string{"0.13.0"}},
			{ID: "0.14", Fallback: []string{"0.14.0"}},
		},
		recipe: recipe{
			Select:  `FILE=zig-linux-$M-$V.tar.xz; URLS="https://ziglang.org/download/$V/$FILE"; SUMKIND=none; FORMAT=txz; STRIP=1`,
			Bins:    []string{"zig"},
			Version: `"$PREFIX/zig" version`,
		},
	},
}
