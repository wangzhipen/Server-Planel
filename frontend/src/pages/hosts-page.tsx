// The hosts: the list, the selected host's details, adding and editing hosts
// and enrolling Agents. State and actions live in pages/hosts/use-hosts-state.ts.
import { useHostsState } from "@/pages/hosts/use-hosts-state";
import { HostsHeader } from "@/pages/hosts/hosts-header";
import { HostsWorkspace } from "@/pages/hosts/hosts-workspace";
import { HostsDialogs } from "@/pages/hosts/hosts-dialogs";

export type HostsPageProps = {
  onNavigate: (path: string) => void;
};

/** Everything the views read: the state and actions of the hosts page. */
export type HostsController = ReturnType<typeof useHostsState>;

export function HostsPage(props: HostsPageProps) {
  const part0 = useHostsState(props);
  const fm: HostsController = { ...part0 };
  return (
    <div className="space-y-6">
      <HostsHeader fm={fm} />
      <HostsWorkspace fm={fm} />
      <HostsDialogs fm={fm} />
    </div>
  );
}
