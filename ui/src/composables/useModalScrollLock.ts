import { computed, onActivated, onDeactivated, onMounted, ref, watch } from 'vue';

const bodyLocks = new WeakMap<HTMLElement, { count: number; overflow: string }>();

export function useModalScrollLock(isOpen: () => boolean) {
  const active = ref(false);
  onMounted(() => { active.value = true; });
  onActivated(() => { active.value = true; });
  onDeactivated(() => { active.value = false; });

  const visible = computed(() => active.value && isOpen());
  watch(visible, (shown, _previous, onCleanup) => {
    if (!shown) return;
    const body = document.body;
    const lock = bodyLocks.get(body) ?? { count: 0, overflow: body.style.overflow };
    if (lock.count === 0) {
      bodyLocks.set(body, lock);
      body.style.overflow = 'hidden';
    }
    lock.count++;

    // Vue runs this on close, deactivation, or component unmount.
    onCleanup(() => {
      if (--lock.count === 0) {
        body.style.overflow = lock.overflow;
        bodyLocks.delete(body);
      }
    });
  }, { flush: 'sync' });
  return visible;
}
