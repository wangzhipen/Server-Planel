'use strict';

(function (root, factory) {
  const api = factory();
  if (typeof module !== 'undefined' && module.exports) module.exports = api;
  root.createHostActionGuard = api.createHostActionGuard;
})(typeof window !== 'undefined' ? window : globalThis, () => {
  function createHostActionGuard() {
    const inFlight = new Map();
    return {
      run(key, task) {
        const normalizedKey = String(key || '');
        if (inFlight.has(normalizedKey)) return inFlight.get(normalizedKey);
        let promise;
        try { promise = Promise.resolve(task()); }
        catch (error) { promise = Promise.reject(error); }
        const tracked = promise.finally(() => {
          if (inFlight.get(normalizedKey) === tracked) inFlight.delete(normalizedKey);
        });
        inFlight.set(normalizedKey, tracked);
        return tracked;
      },
      has(key) { return inFlight.has(String(key || '')); },
    };
  }
  return { createHostActionGuard };
});
