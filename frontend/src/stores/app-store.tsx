import { createContext, useContext, useMemo, useState, type ReactNode } from "react";

interface AppStoreValue {
  selectedHostId: string;
  setSelectedHostId: (hostId: string) => void;
}

const AppStoreContext = createContext<AppStoreValue | null>(null);

export function AppStoreProvider({ children }: { children: ReactNode }) {
  const [selectedHostId, setSelectedHostId] = useState("");
  const value = useMemo(() => ({ selectedHostId, setSelectedHostId }), [selectedHostId]);
  return <AppStoreContext.Provider value={value}>{children}</AppStoreContext.Provider>;
}

export function useAppStore() {
  const value = useContext(AppStoreContext);
  if (!value) throw new Error("useAppStore must be used inside AppStoreProvider");
  return value;
}
