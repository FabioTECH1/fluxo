import { ref } from 'vue'

// The simulated deployment endpoint provides its own output. Never open a
// dashboard log socket against the public website.
export function useWebSocket() {
  const logs = ref<string[]>([])
  const clear = () => { logs.value = [] }
  return { logs, isConnected: ref(false), connect: clear, disconnect: clear, clear }
}
