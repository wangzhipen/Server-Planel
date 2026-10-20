package k8s

import (
	"encoding/base64"
	"errors"
	"strings"

	"github.com/goccy/go-yaml"
)

// Kubeconfig is one context of an imported kubeconfig, resolved.
type Kubeconfig struct {
	Context string
	Server  string
	CA      []byte
	Token   string
	CertPEM []byte
	KeyPEM  []byte
}

type kubeconfigFile struct {
	CurrentContext string `yaml:"current-context"`
	Clusters       []struct {
		Name    string `yaml:"name"`
		Cluster struct {
			Server                   string `yaml:"server"`
			CertificateAuthorityData string `yaml:"certificate-authority-data"`
			CertificateAuthority     string `yaml:"certificate-authority"`
			InsecureSkipTLSVerify    bool   `yaml:"insecure-skip-tls-verify"`
			ProxyURL                 string `yaml:"proxy-url"`
		} `yaml:"cluster"`
	} `yaml:"clusters"`
	Contexts []struct {
		Name    string `yaml:"name"`
		Context struct {
			Cluster string `yaml:"cluster"`
			User    string `yaml:"user"`
		} `yaml:"context"`
	} `yaml:"contexts"`
	Users []struct {
		Name string `yaml:"name"`
		User struct {
			Token                 string         `yaml:"token"`
			TokenFile             string         `yaml:"tokenFile"`
			ClientCertificateData string         `yaml:"client-certificate-data"`
			ClientKeyData         string         `yaml:"client-key-data"`
			ClientCertificate     string         `yaml:"client-certificate"`
			ClientKey             string         `yaml:"client-key"`
			Username              string         `yaml:"username"`
			Exec                  map[string]any `yaml:"exec"`
			AuthProvider          map[string]any `yaml:"auth-provider"`
		} `yaml:"user"`
	} `yaml:"users"`
}

// ParseKubeconfig resolves one context (the current one when name is
// empty). Credentials that would make the panel run a program (exec plugins,
// auth providers) or read files on the panel host are refused.
func ParseKubeconfig(text, name string) (Kubeconfig, []string, error) {
	var file kubeconfigFile
	if len(text) > 256<<10 {
		return Kubeconfig{}, nil, errors.New("kubeconfig 过大 / the kubeconfig is too large")
	}
	if err := yaml.Unmarshal([]byte(text), &file); err != nil {
		return Kubeconfig{}, nil, errors.New("kubeconfig 格式不正确 / the kubeconfig cannot be parsed")
	}
	var names []string
	for _, context := range file.Contexts {
		names = append(names, context.Name)
	}
	if name == "" {
		name = file.CurrentContext
	}
	if name == "" && len(names) == 1 {
		name = names[0]
	}
	out := Kubeconfig{Context: name}
	var clusterName, userName string
	found := false
	for _, context := range file.Contexts {
		if context.Name == name {
			clusterName, userName, found = context.Context.Cluster, context.Context.User, true
		}
	}
	if !found {
		return out, names, errors.New("kubeconfig 里没有找到要使用的上下文 / the context was not found")
	}
	for _, cluster := range file.Clusters {
		if cluster.Name != clusterName {
			continue
		}
		c := cluster.Cluster
		if c.InsecureSkipTLSVerify {
			return out, names, errors.New("不支持跳过证书校验的集群配置，请提供集群 CA / insecure-skip-tls-verify is not supported")
		}
		if c.CertificateAuthority != "" {
			return out, names, errors.New("集群 CA 需要内嵌在 kubeconfig 里（certificate-authority-data） / embed the CA as certificate-authority-data")
		}
		if c.ProxyURL != "" {
			return out, names, errors.New("不支持 proxy-url / proxy-url is not supported")
		}
		out.Server = strings.TrimSpace(c.Server)
		if c.CertificateAuthorityData != "" {
			ca, err := base64.StdEncoding.DecodeString(strings.TrimSpace(c.CertificateAuthorityData))
			if err != nil {
				return out, names, errors.New("invalid certificate-authority-data")
			}
			out.CA = ca
		}
	}
	if out.Server == "" {
		return out, names, errors.New("kubeconfig 里没有集群地址 / the cluster has no server address")
	}
	for _, user := range file.Users {
		if user.Name != userName {
			continue
		}
		u := user.User
		switch {
		case u.Exec != nil:
			return out, names, errors.New("不支持 exec 插件凭据（会在面板上执行外部命令），请改用服务账号令牌或证书 / exec credential plugins are not supported")
		case u.AuthProvider != nil:
			return out, names, errors.New("不支持 auth-provider 凭据，请改用服务账号令牌或证书 / auth-provider credentials are not supported")
		case u.TokenFile != "" || u.ClientCertificate != "" || u.ClientKey != "":
			return out, names, errors.New("凭据需要内嵌在 kubeconfig 里，不能引用文件 / credentials must be embedded, not file paths")
		case u.Username != "":
			return out, names, errors.New("不支持用户名密码凭据 / basic authentication is not supported")
		}
		out.Token = strings.TrimSpace(u.Token)
		if u.ClientCertificateData != "" {
			cert, err := base64.StdEncoding.DecodeString(strings.TrimSpace(u.ClientCertificateData))
			if err != nil {
				return out, names, errors.New("invalid client-certificate-data")
			}
			key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(u.ClientKeyData))
			if err != nil {
				return out, names, errors.New("invalid client-key-data")
			}
			out.CertPEM, out.KeyPEM = cert, key
		}
	}
	if out.Token == "" && len(out.CertPEM) == 0 {
		return out, names, errors.New("kubeconfig 里没有可用的凭据 / the kubeconfig has no usable credentials")
	}
	return out, names, nil
}
