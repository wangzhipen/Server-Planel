import { useEffect, useState } from "react";

export function useAsync<T>(factory: () => Promise<T>, dependencies: readonly unknown[]) {
  const [state, setState] = useState<{ data?: T; loading: boolean; error?: Error }>({ loading: true });
  const [reloadToken, setReloadToken] = useState(0);

  useEffect(() => {
    let active = true;
    setState({ loading: true });
    factory()
      .then((data) => active && setState({ data, loading: false }))
      .catch((error: unknown) => active && setState({ loading: false, error: error instanceof Error ? error : new Error(String(error)) }));
    return () => {
      active = false;
    };
    // The factory is intentionally supplied by the page seam; dependencies describe its inputs.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...dependencies, reloadToken]);

  return { ...state, reload: () => setReloadToken((value) => value + 1) };
}
