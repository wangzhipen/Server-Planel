import { createContext, useContext, type ReactNode } from "react";

const WorkbenchVisibilityContext = createContext(true);
const WorkbenchEmbeddedContext = createContext(false);

export function WorkbenchVisibilityProvider({
  active,
  children,
}: {
  active: boolean;
  children: ReactNode;
}) {
  return (
    <WorkbenchEmbeddedContext.Provider value>
      <WorkbenchVisibilityContext.Provider value={active}>
        {children}
      </WorkbenchVisibilityContext.Provider>
    </WorkbenchEmbeddedContext.Provider>
  );
}

export function useWorkbenchVisible() {
  return useContext(WorkbenchVisibilityContext);
}

export function useWorkbenchEmbedded() {
  return useContext(WorkbenchEmbeddedContext);
}
