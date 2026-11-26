//go:build windows && !native_webview2loader

package webviewloader

import (
	"os"
	"path/filepath"
	"runtime"

	"golang.org/x/sys/windows/registry"
)

const (
	kNumChannels              = 4
	kInstallKeyPath           = "Software\\Microsoft\\EdgeUpdate\\ClientState\\"
	kClientsKeyPath           = "Software\\Microsoft\\EdgeUpdate\\Clients\\"
	kMinimumCompatibleVersion = "86.0.616.0"
)

var (
	kChannelName = [kNumChannels]string{
		"", "beta", "dev", "canary", // "internal"
	}

	kChannelUuid = [kNumChannels]string{
		"{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}",
		"{2CD8A007-E189-409D-A2C8-9AF4EF3C72AA}",
		"{0D50BFEC-CD6A-4F9A-964C-C7416E3ACB10}",
		"{65C35B14-6C1D-4122-AC46-7148CC9D6497}",
		//"{BE59E8FD-089A-411B-A3B0-051D9E417818}",
	}

	minimumCompatibleVersion, _ = parseVersion(kMinimumCompatibleVersion)
)

func findInstalledClientDll(preferCanary bool) (clientPath string, version *version, err error) {
	for i := 0; i < kNumChannels; i++ {
		channel := i
		if preferCanary {
			channel = (kNumChannels - 1) - i
		}

		uuid := kChannelUuid[channel]
		for _, checkSystem := range []bool{true, false} {
			for _, view := range []uint32{registry.WOW64_32KEY, registry.WOW64_64KEY} {
				clientPath, version, err := findInstalledClientDllForChannel(uuid, checkSystem, view)
				if err != nil {
					continue
				}
				version.channel = kChannelName[channel]
				return clientPath, version, nil
			}
		}
	}
	if clientPath, ver, ok := findClientDllInStandardDirs(currentArch()); ok {
		return clientPath, ver, nil
	}
	return "", nil, errNoClientDLLFound
}

func currentArch() string {
	switch runtime.GOARCH {
	case "arm64":
		return "arm64"
	case "amd64":
		return "x64"
	case "386":
		return "x86"
	default:
		return ""
	}
}

// HasMismatchedArchWebView2 reports whether a WebView2 Runtime is installed on
// this machine for a different CPU architecture (for example 32-bit x86 on a
// 64-bit amd64 client), which explains why the runtime cannot be loaded.
func HasMismatchedArchWebView2() bool {
	want := currentArch()
	for _, alt := range []string{"x86", "x64", "arm64"} {
		if alt == want {
			continue
		}
		if _, _, ok := findClientDllInStandardDirs(alt); ok {
			return true
		}
	}
	return false
}

func findInstalledClientDllForChannel(uuid string, system bool, wowView uint32) (clientPath string, clientVersion *version, err error) {
	key := registry.LOCAL_MACHINE
	if !system {
		key = registry.CURRENT_USER
	}

	if folder := readRegistryWebViewFolder(key, kInstallKeyPath+uuid, wowView); folder != "" {
		if dllPath, ver, ok := validateVersionedFolder(folder, currentArch()); ok {
			return dllPath, ver, nil
		}
	}
	if folder := readRegistryClientsFolder(key, kClientsKeyPath+uuid, wowView); folder != "" {
		if dllPath, ver, ok := validateVersionedFolder(folder, currentArch()); ok {
			return dllPath, ver, nil
		}
	}
	return "", nil, errNoClientDLLFound
}

func readRegistryWebViewFolder(root registry.Key, subKey string, wowView uint32) string {
	regKey, err := registry.OpenKey(root, subKey, registry.READ|wowView)
	if err != nil {
		return ""
	}
	defer regKey.Close()
	folder, _, err := regKey.GetStringValue("EBWebView")
	if err != nil {
		return ""
	}
	return folder
}

func readRegistryClientsFolder(root registry.Key, subKey string, wowView uint32) string {
	regKey, err := registry.OpenKey(root, subKey, registry.READ|wowView)
	if err != nil {
		return ""
	}
	defer regKey.Close()
	location, _, err := regKey.GetStringValue("location")
	if err != nil || location == "" {
		return ""
	}
	pv, _, err := regKey.GetStringValue("pv")
	if err != nil || pv == "" {
		return ""
	}
	return filepath.Join(location, pv)
}

func validateVersionedFolder(folder, arch string) (string, *version, bool) {
	if folder == "" || arch == "" {
		return "", nil, false
	}
	ver, err := parseVersion(filepath.Base(folder))
	if err != nil || ver.compare(minimumCompatibleVersion) < 0 {
		return "", nil, false
	}
	dllPath := filepath.Join(folder, "EBWebView", arch, "EmbeddedBrowserWebView.dll")
	if _, err := os.Stat(dllPath); err != nil {
		return "", nil, false
	}
	return dllPath, &ver, true
}

func standardWebView2Roots() []string {
	candidates := []string{}
	for _, base := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LOCALAPPDATA")} {
		if base == "" {
			continue
		}
		candidates = append(candidates,
			filepath.Join(base, "Microsoft", "EdgeWebView", "Application"),
			filepath.Join(base, "Microsoft", "Edge", "Application"),
		)
	}
	return candidates
}

func findClientDllInStandardDirs(arch string) (string, *version, bool) {
	return findClientDllInRoots(standardWebView2Roots(), arch)
}

func findClientDllInRoots(roots []string, arch string) (string, *version, bool) {
	if arch == "" {
		return "", nil, false
	}
	var bestPath string
	var bestVer version
	found := false
	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			dllPath, ver, ok := validateVersionedFolder(filepath.Join(root, entry.Name()), arch)
			if !ok {
				continue
			}
			if !found || ver.compare(bestVer) > 0 {
				bestPath = dllPath
				bestVer = *ver
				found = true
			}
		}
		if found {
			return bestPath, &bestVer, true
		}
	}
	return "", nil, false
}
