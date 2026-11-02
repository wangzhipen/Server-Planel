import { createContext, useContext, type ReactNode } from "react";

const WorkbenchVisibilityContext = createContext(true);
const WorkbenchFocusedContext = createContext(true);
const WorkbenchEmbeddedContext = createContext(false);
const WorkbenchPathContext = createContext<string | undefined>(undefined);

export function WorkbenchVisibilityProvider({
  active,
  focused = active,
  path,
  children,
}: {
  active: boolean;
  focused?: boolean;
  path?: string;
  children: ReactNode;
}) {
  return (
    <WorkbenchEmbeddedContext.Provider value>
      <WorkbenchVisibilityContext.Provider value={active}>
        <WorkbenchFocusedContext.Provider value={focused}>
          <WorkbenchPathContext.Provider value={path}>{children}</WorkbenchPathContext.Provider>
        </WorkbenchFocusedContext.Provider>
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

/** The tab this page lives in, which is not the address bar's path when it is in the background or a split. */
export function useWorkbenchPath() { return useContext(WorkbenchPathContext); }
