// Copy for pages/k8s/k8s-import.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "k8sImport",
  {
    conversionFailed: "转换失败",
    deployToK8s: "部署 {name} 到 K8s",
    deployFromTheSoftware: "从软件市场部署",
    convertsADockerApp: "把 Docker 应用转换成 K8s 对象：密码放进密钥，数据目录变成存储申请，端口变成服务，依赖关系改为启动等待。转换后可以检查和修改 YAML 再部署。",
    goesToTheNamespace: "{name} 将部署到命名空间 {ns}。",
    theYamlContainsGenerated: "YAML 里包含自动生成的密码，请勿外传。",
    notConvertible: "不能转换",
    namespace: "命名空间",
    pullImagesThroughA: "镜像从国内镜像源拉取",
    back: "返回",
    cancel: "取消",
    reviewYamlAndDeploy: "检查 YAML 并部署",
    convert: "转换",
  },
  {
    conversionFailed: "Conversion failed",
    deployToK8s: "Deploy {name} to K8s",
    deployFromTheSoftware: "Deploy from the software market",
    convertsADockerApp: "Converts a Docker app: passwords into a secret, data directories into claims, ports into services, depends_on into start-up waits. Review and edit the YAML before it is applied.",
    goesToTheNamespace: "{name} goes to the namespace {ns}.",
    theYamlContainsGenerated: "The YAML contains generated passwords; keep it private.",
    notConvertible: "Not convertible",
    namespace: "Namespace",
    pullImagesThroughA: "Pull images through a mirror",
    back: "Back",
    cancel: "Cancel",
    reviewYamlAndDeploy: "Review YAML and deploy",
    convert: "Convert",
  },
);
