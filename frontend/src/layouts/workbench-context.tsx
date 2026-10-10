import { createContext, useContext, type ReactNode } from "react";

const WorkbenchVisibilityContext = createContext(true);
const WorkbenchFocusedContext = createContext(true);
const WorkbenchEmbeddedContext = createContext(false);

export function WorkbenchVisibilityProvider({
  active,
  focused = active,
  children,
}: {
  active: boolean;
  focused?: boolean;
  children: ReactNode;
}) {
  return (
    <WorkbenchEmbeddedContext.Provider value>
      <WorkbenchVisibilityContext.Provider value={active}>
        <WorkbenchFocusedContext.Provider value={focused}>{children}</WorkbenchFocusedContext.Provider>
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

export function useWorkbenchFocused() { return useContext(WorkbenchFocusedContext); }
