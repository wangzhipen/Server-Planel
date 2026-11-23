package api

// Plugin source signing: trusted publishers, the policy for unsigned
// plugins, and checking a package before it is previewed or installed.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	pluginregistry "github.com/dapenginfo/server-panel-v4/internal/plugin"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/gin-gonic/gin"
)

const pluginTrustKey = "plugins.trust"

// pluginTrust keeps the signing policy in settings; without settings every
// plugin installs as before, unsigned.
type pluginTrust struct {
	settings *settings.Service
	audit    audit.Recorder
	mu       sync.Mutex
}

func (t *pluginTrust) load(ctx context.Context) (pluginregistry.TrustPolicy, error) {
	var policy pluginregistry.TrustPolicy
	if t == nil || t.settings == nil {
		return policy, nil
	}
	_, err := t.settings.GetJSON(ctx, pluginTrustKey, &policy)
	return policy, err
}

func (t *pluginTrust) update(ctx context.Context, change func(*pluginregistry.TrustPolicy) error) (pluginregistry.TrustPolicy, error) {
	if t == nil || t.settings == nil {
		return pluginregistry.TrustPolicy{}, errors.New("plugin trust unavailable")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	policy, err := t.load(ctx)
	if err != nil {
		return policy, err
	}
	if err := change(&policy); err != nil {
		return policy, err
	}
	return policy, t.settings.SetJSON(ctx, pluginTrustKey, policy)
}

// recordSigner remembers who signed an installed plugin, or forgets a
// signer when the plugin was replaced by an unsigned manifest.
func (t *pluginTrust) recordSigner(ctx context.Context, id, version string, check pluginregistry.SignatureCheck) {
	if t == nil || t.settings == nil || id == "" {
		return
	}
	_, _ = t.update(ctx, func(policy *pluginregistry.TrustPolicy) error {
		if check.State != pluginregistry.SignatureVerified {
			delete(policy.Signers, id)
			return nil
		}
		if policy.Signers == nil {
			policy.Signers = map[string]pluginregistry.Signer{}
		}
		policy.Signers[id] = pluginregistry.Signer{Publisher: check.Publisher, Version: version, At: time.Now().UTC()}
		return nil
	})
}

func (t *pluginTrust) signers(ctx context.Context) map[string]pluginregistry.Signer {
	policy, err := t.load(ctx)
	if err != nil {
		return nil
	}
	return policy.Signers
}

// withSigner adds the publisher that signed this version of the plugin.
func withSigner(result gin.H, item pluginregistry.Plugin, signers map[string]pluginregistry.Signer) gin.H {
	if signer, ok := signers[item.ID]; ok && signer.Version == item.Version {
		result["signer"] = signer.Publisher
	}
	return result
}

// readPackage turns an install or preview request into a manifest and what
// its signature says, writing the error itself when it can't.
func (h *PluginHandler) readPackage(c *gin.Context, install bool) (generated.V8PluginInstallRequest, pluginregistry.Manifest, pluginregistry.SignatureCheck, bool) {
	var input generated.V8PluginInstallRequest
	var check pluginregistry.SignatureCheck
	if err := c.ShouldBindJSON(&input); err != nil || (len(input.Manifest) == 0 && strings.TrimSpace(input.ManifestText) == "") {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid plugin manifest"})
		return input, pluginregistry.Manifest{}, check, false
	}
	var data []byte
	var pkg *pluginregistry.Package
	var err error
	if strings.TrimSpace(input.ManifestText) != "" {
		data, pkg, err = pluginregistry.OpenPackage([]byte(input.ManifestText))
	} else {
		data, err = json.Marshal(input.Manifest)
	}
	if err != nil {
		writePluginServiceError(c, err)
		return input, pluginregistry.Manifest{}, check, false
	}
	manifest, err := pluginregistry.ParseManifest(data)
	if err != nil {
		writePluginServiceError(c, err)
		return input, pluginregistry.Manifest{}, check, false
	}
	policy, err := h.trust.load(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "读取插件签名策略失败"})
		return input, manifest, check, false
	}
	check = policy.Check(data, pkg)
	if install {
		if err := policy.Allow(check); err != nil {
			writePluginSignatureError(c, err, check)
			return input, manifest, check, false
		}
	}
	return input, manifest, check, true
}

func writePluginSignatureError(c *gin.Context, err error, check pluginregistry.SignatureCheck) {
	message := "签名校验失败：插件内容与发布者 %s 的签名不符，可能被篡改，已拒绝安装"
	if errors.Is(err, pluginregistry.ErrUnsignedRefused) {
		message = "当前策略只允许安装受信任发布者签名的插件"
		if check.State == pluginregistry.SignatureUnknownPublisher {
			message = "发布者 %s 不在受信任列表中，当前策略只允许安装受信任发布者签名的插件"
		}
	}
	if strings.Contains(message, "%s") {
		message = strings.Replace(message, "%s", check.Publisher, 1)
	}
	c.JSON(http.StatusForbidden, gin.H{"success": false, "message": message, "signature": check})
}

func (h *PluginHandler) Trust(c *gin.Context) {
	if !h.adminOnly(c) {
		return
	}
	policy, err := h.trust.load(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "读取插件签名策略失败"})
		return
	}
	c.JSON(http.StatusOK, trustResponse(policy))
}

func (h *PluginHandler) UpdateTrust(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok || !h.adminOnly(c) {
		return
	}
	var input generated.V8PluginTrustUpdate
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid plugin trust request"})
		return
	}
	items := make([]pluginregistry.Publisher, 0, len(input.Publishers))
	for _, item := range input.Publishers {
		items = append(items, pluginregistry.Publisher{Name: item.Name, PublicKey: item.PublicKey})
	}
	policy, err := h.trust.update(c.Request.Context(), func(policy *pluginregistry.TrustPolicy) error {
		publishers, err := pluginregistry.NormalizePublishers(items, policy.Publishers, time.Now())
		if err != nil {
			return err
		}
		policy.Publishers, policy.RequireSigned = publishers, input.RequireSigned
		return nil
	})
	if errors.Is(err, pluginregistry.ErrBadPublisher) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "发布者名称只能用小写字母、数字、点、横线和下划线，公钥必须是 Base64 编码的 32 字节 Ed25519 公钥，且不能重复"})
		return
	}
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "保存插件签名策略失败"})
		return
	}
	names := make([]string, 0, len(policy.Publishers))
	for _, item := range policy.Publishers {
		names = append(names, item.Name+"("+pluginregistry.KeyFingerprint(item.PublicKey)+")")
	}
	if h.trust != nil && h.trust.audit != nil {
		username := actor.ID
		if p, ok := server.CurrentPrincipal(c); ok && strings.TrimSpace(p.Username) != "" {
			username = p.Username
		}
		message := "require signed: " + map[bool]string{true: "yes", false: "no"}[policy.RequireSigned] + "; publishers: " + strings.Join(names, ", ")
		audit.RecordBestEffort(c.Request.Context(), h.trust.audit, audit.Event{UserID: actor.ID, Username: username, Role: actor.Role, Action: "plugin.trust", Target: "plugins", Outcome: "success", Message: message})
	}
	c.JSON(http.StatusOK, trustResponse(policy))
}

func (h *PluginHandler) adminOnly(c *gin.Context) bool {
	actor, ok := actorFromContext(c)
	if !ok {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(actor.Role), "admin") {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return false
	}
	return true
}

func trustResponse(policy pluginregistry.TrustPolicy) gin.H {
	publishers := make([]gin.H, 0, len(policy.Publishers))
	for _, item := range policy.Publishers {
		publishers = append(publishers, gin.H{"name": item.Name, "publicKey": item.PublicKey, "fingerprint": pluginregistry.KeyFingerprint(item.PublicKey), "addedAt": item.AddedAt.UTC().Format(time.RFC3339)})
	}
	return gin.H{"success": true, "requireSigned": policy.RequireSigned, "publishers": publishers}
}
