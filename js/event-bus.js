/** 模块间发布/订阅事件总线。 */
const EventBus = (() => {
  const listeners = new Map();
  return {
    on(event, fn) { listeners.set(event, [...(listeners.get(event) || []), fn]); },
    off(event, fn) { listeners.set(event, (listeners.get(event) || []).filter(item => item !== fn)); },
    emit(event, data) { (listeners.get(event) || []).forEach(fn => fn(data)); },
  };
})();
