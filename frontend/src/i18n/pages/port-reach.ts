// Copy for pages/port-reach.tsx, moved out of inline tx() calls (scripts/i18n-move.mjs).
import { definePageMessages } from "@/i18n";

definePageMessages(
  "portReach",
  {
    reachableFromOutsideOn: "外网能否连上 {port}",
    publicAddress: "对外地址",
    publicIpOrDomain: "公网 IP 或域名",
    checking: "检测中…",
    checkFromProbeNodes: "从拨测节点检测",
    thisPortListensOn: "这个端口只监听本机地址，外部本来就连不上；要对外提供服务，需要让程序监听 0.0.0.0 或网卡地址。",
    isAPrivateAddress: "{address} 是内网地址，只有同一网络里的节点能连到；检测外网请填公网 IP 或域名。",
    noProbeNodesAre: "没有可用的拨测节点。",
    everyNodeConnected: "所有节点都能连上。",
    someNodesCouldNot: "部分节点连不上：可能是安全组或防火墙只放行了部分来源，或线路问题。",
    noNodeConnectedCheck: "所有节点都连不上：检查云服务器安全组、主机防火墙，以及程序监听的地址。",
    noNodeRanThe: "没有节点执行检测。",
  },
  {
    reachableFromOutsideOn: "Reachable from outside on {port}",
    publicAddress: "Public address",
    publicIpOrDomain: "Public IP or domain",
    checking: "Checking…",
    checkFromProbeNodes: "Check from probe nodes",
    thisPortListensOn: "This port listens on a local address only, so nothing outside can reach it; listen on 0.0.0.0 or an interface address to serve outside.",
    isAPrivateAddress: "{address} is a private address that only nodes in the same network reach; enter the public IP or domain to test from outside.",
    noProbeNodesAre: "No probe nodes are available.",
    everyNodeConnected: "Every node connected.",
    someNodesCouldNot: "Some nodes could not connect: a security group or firewall may allow only some sources, or a route is failing.",
    noNodeConnectedCheck: "No node connected: check the cloud security group, the host firewall and the address the program listens on.",
    noNodeRanThe: "No node ran the check.",
  },
);
