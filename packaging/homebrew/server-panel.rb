cask "server-panel" do
  arch arm: "arm64", intel: "amd64"

  version "{{VERSION}}"
  sha256 arm:   "{{ARM64_SHA256}}",
         intel: "{{INTEL_SHA256}}"

  url "{{BASE_URL}}/desktop/ServerPanel-#{version}-darwin-#{arch}.dmg"
  name "Server Panel"
  desc "Multi-host server operations workbench, terminal, SFTP sync, and AI Ops desktop client"
  homepage "https://github.com/wangzhipen/Server-Planel"

  livecheck do
    url "{{BASE_URL}}/desktop/update-darwin.json"
    strategy :json do |json|
      json["version"]
    end
  end

  app "Server Panel.app"

  zap trash: [
    "~/Library/Application Support/ServerPanel",
    "~/Library/Caches/com.serverpanel.desktop",
    "~/Library/Preferences/com.serverpanel.desktop.plist",
  ]
end
