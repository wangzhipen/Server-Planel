import { useState } from "react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";

export type CustomContainerSpec = {
  containerName: string;
  imageRef: string;
  ports: string[];
  env: string[];
  binds: string[];
  restartPolicy: string;
  memoryMiB: number;
  cpuMilli: number;
  command: string[];
};

const systemDirs = ["/etc", "/proc", "/sys", "/dev", "/boot", "/root", "/run", "/var/run", "/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/var/lib/docker", "/var/lib/containerd", "/opt/server-panel", "/var/lib/server-panel", "/etc/server-panel"];

function lines(value: string) {
  return value.split(/\r?\n/).map((line) => line.trim()).filter(Boolean);
}

/** Splits a command line on spaces, keeping "quoted parts" together. */
export function splitCommand(value: string) {
  const parts: string[] = [];
  const pattern = /"([^"]*)"|'([^']*)'|(\S+)/g;
  let match: RegExpExecArray | null;
  while ((match = pattern.exec(value))) parts.push(match[1] ?? match[2] ?? match[3]);
  return parts;
}

/** Checks a custom container form the way the server will; returns the first problem. */
export function checkCustomSpec(spec: CustomContainerSpec, tx: (zh: string, en: string, values?: Record<string, string | number>) => string) {
  if (!/^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/.test(spec.containerName) || spec.containerName.toLowerCase().startsWith("server-panel")) return tx("容器名称只能用字母、数字、点、下划线和连字符（不能以 server-panel 开头）", "Use letters, digits, dot, underscore and hyphen for the name (not starting with server-panel)");
  if (!/^[a-z0-9][a-z0-9._/:@-]{0,254}$/.test(spec.imageRef) || spec.imageRef.includes("..")) return tx("镜像名称无效，例如 nginx:1.27 或 mysql:8.0", "Invalid image, e.g. nginx:1.27 or mysql:8.0");
  for (const port of spec.ports) if (!/^(?:\d{1,3}(?:\.\d{1,3}){3}:)?\d{1,5}:\d{1,5}(?:\/(tcp|udp))?$/.test(port)) return tx("端口映射格式：宿主端口:容器端口，例如 8080:80 或 127.0.0.1:3306:3306（{port}）", "Port format: host:container, e.g. 8080:80 or 127.0.0.1:3306:3306 ({port})", { port });
  for (const item of spec.env) if (!/^[A-Za-z_][A-Za-z0-9_.-]*=/.test(item)) return tx("环境变量格式：名称=值（{item}）", "Environment format: NAME=value ({item})", { item: item.split("=")[0] });
  for (const bind of spec.binds) {
    const parts = bind.split(":");
    if (parts.length < 2 || parts.length > 3 || !parts[1].startsWith("/") || (parts[2] && parts[2] !== "ro" && parts[2] !== "rw")) return tx("目录挂载格式：宿主目录:容器目录[:ro]，例如 /srv/www:/usr/share/nginx/html（{bind}）", "Mount format: host dir:container dir[:ro], e.g. /srv/www:/usr/share/nginx/html ({bind})", { bind });
    const source = parts[0];
    if (source.startsWith("/") && (source === "/" || source.includes("..") || source.endsWith("docker.sock") || systemDirs.some((dir) => source === dir || source.startsWith(dir + "/")))) return tx("{dir} 是系统目录，不能挂载进容器", "{dir} is a system directory and cannot be mounted", { dir: source });
  }
  return "";
}

export function CustomContainerForm({ disabled, busy, localImages, onSubmit }: { disabled: boolean; busy: boolean; localImages: string[]; onSubmit: (spec: CustomContainerSpec) => Promise<boolean> }) {
  const { tx } = useI18n();
  const [name, setName] = useState("");
  const [image, setImage] = useState("");
  const [ports, setPorts] = useState("");
  const [env, setEnv] = useState("");
  const [binds, setBinds] = useState("");
  const [restart, setRestart] = useState("unless-stopped");
  const [memory, setMemory] = useState("");
  const [command, setCommand] = useState("");
  const [problem, setProblem] = useState("");
  const input = "h-10 w-full rounded-md border bg-background px-3 text-sm";
  const area = "w-full rounded-md border bg-background p-2 font-mono text-xs";
  async function submit() {
    const spec: CustomContainerSpec = { containerName: name.trim(), imageRef: image.trim().toLowerCase(), ports: lines(ports), env: lines(env), binds: lines(binds), restartPolicy: restart, memoryMiB: Number(memory) || 0, cpuMilli: 0, command: splitCommand(command.trim()) };
    const issue = checkCustomSpec(spec, tx);
    setProblem(issue);
    if (issue) return;
    if (await onSubmit(spec)) { setName(""); setCommand(""); }
  }
  return (
    <div className="space-y-3">
      <div className="grid gap-2 md:grid-cols-[1fr_1.4fr_10rem_9rem]">
        <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("容器名称", "Name")}</span><Input value={name} onChange={(event) => setName(event.target.value)} placeholder="my-nginx" className={input} /></label>
        <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("镜像", "Image")}</span><Input value={image} onChange={(event) => setImage(event.target.value)} placeholder="nginx:1.27" list="docker-local-images" className={`w-auto ${input} font-mono`} /><datalist id="docker-local-images">{localImages.map((item) => <option key={item} value={item} />)}</datalist></label>
        <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("自动重启", "Restart")}</span><Select value={restart} onChange={(event) => setRestart(event.target.value)} className={input}><option value="unless-stopped">{tx("除非手动停止", "Unless stopped")}</option><option value="always">{tx("总是", "Always")}</option><option value="on-failure">{tx("出错时", "On failure")}</option><option value="no">{tx("不重启", "Never")}</option></Select></label>
        <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("内存上限 MB（可空）", "Memory MB (optional)")}</span><Input type="number" min={16} value={memory} onChange={(event) => setMemory(event.target.value)} placeholder={tx("不限制", "No limit")} className={input} /></label>
      </div>
      <div className="grid gap-3 md:grid-cols-3">
        <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("端口映射（每行一个）", "Ports (one per line)")}</span><Textarea value={ports} onChange={(event) => setPorts(event.target.value)} rows={3} placeholder={"8080:80\n127.0.0.1:3306:3306"} className={area} /></label>
        <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("环境变量（每行 名称=值）", "Environment (NAME=value per line)")}</span><Textarea value={env} onChange={(event) => setEnv(event.target.value)} rows={3} placeholder={"TZ=Asia/Shanghai\nMYSQL_ROOT_PASSWORD=..."} className={area} /></label>
        <label className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("目录挂载（每行 宿主:容器[:ro]）", "Mounts (host:container[:ro] per line)")}</span><Textarea value={binds} onChange={(event) => setBinds(event.target.value)} rows={3} placeholder={"/srv/www:/usr/share/nginx/html:ro\nmydata:/var/lib/mysql"} className={area} /></label>
      </div>
      <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{tx("启动命令（可空，留空用镜像默认命令）", "Command (optional; empty uses the image default)")}</span><Input value={command} onChange={(event) => setCommand(event.target.value)} placeholder='redis-server --appendonly yes' className={`w-auto ${input} font-mono`} /></label>
      <p className="text-xs text-muted-foreground">{tx("镜像不在本机时会先自动拉取。为了服务器安全，不支持特权模式，也不能挂载 /etc、/root、/usr 等系统目录和 Docker 自身。环境变量的值不会写入任务记录。", "Missing images are pulled first. For the server's safety, privileged mode is not offered and system directories (/etc, /root, /usr…) and Docker itself cannot be mounted. Environment values are not stored in task records.")}</p>
      {problem && <p role="alert" className="text-sm text-destructive">{problem}</p>}
      <Button disabled={disabled || busy || !name.trim() || !image.trim()} onClick={() => void submit()}>{busy ? tx("正在执行…", "Running…") : tx("创建并启动", "Create and start")}</Button>
    </div>
  );
}
