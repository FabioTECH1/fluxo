import { ref } from 'vue'
import { useAuthStore } from '../stores/auth'

const truncatedOutput = '[managed] Earlier output was truncated. Showing recent output.\n'

export function useWebSocket(maxHistoryCharacters = 0) {
  const logs = ref<string[]>([])
  const isConnected = ref(false)
  let ws: WebSocket | null = null
  let buf: string[] = []
  let flushTimer: number | null = null
  let bufferedCharacters = 0
  let history: string[] = []
  let historyCharacters = 0
  let truncated = false

  function retain(parts: string[], size: number, text: string) {
    if (maxHistoryCharacters && text.length > maxHistoryCharacters) {
      text = text.slice(-maxHistoryCharacters)
      truncated = true
    }
    parts.push(text)
    size += text.length
    if (!maxHistoryCharacters) return size
    let dropped = 0
    while (size > maxHistoryCharacters || parts.length - dropped > 4096) {
      size -= parts[dropped++].length
    }
    if (dropped > 0) {
      parts.splice(0, dropped)
      truncated = true
    }
    return size
  }

  function flush() {
    flushTimer = null
    if (!buf.length) return
    if (maxHistoryCharacters) {
      for (const part of buf) historyCharacters = retain(history, historyCharacters, part)
      logs.value = truncated ? [truncatedOutput, ...history] : [...history]
    } else {
      logs.value.push(...buf)
    }
    buf = []
    bufferedCharacters = 0
  }

  function connect(siteId: string | number, options: { deploymentId?: string | number; commandId?: string | number; replay?: boolean } = {}) {
    disconnect()
    if (!/^[1-9]\d*$/.test(String(siteId))) return
    const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
    const token = useAuthStore().token
    const params = new URLSearchParams({
      site_id: String(siteId),
      token: token || '',
    })
    if (options.deploymentId && /^[1-9]\d*$/.test(String(options.deploymentId))) {
      params.set('deployment_id', String(options.deploymentId))
    }
    if (options.commandId && /^[1-9]\d*$/.test(String(options.commandId))) {
      params.set('command_id', String(options.commandId))
    }
    if (options.replay) {
      params.set('replay', '1')
    }
    const socket = new WebSocket(`${protocol}//${window.location.host}/api/v1/ws?${params.toString()}`)
    ws = socket

    socket.onopen = () => {
      if (ws === socket) isConnected.value = true
    }

    socket.onmessage = (event) => {
      if (ws !== socket) return
      const line = String(event.data)
      if (!line) return
      bufferedCharacters = retain(buf, bufferedCharacters, line)
      if (!flushTimer) {
        flushTimer = window.setTimeout(flush, 100)
      }
    }

    socket.onclose = () => {
      if (ws === socket) isConnected.value = false
    }
    socket.onerror = () => {
      if (ws === socket) isConnected.value = false
    }
  }

  function disconnect() {
    if (flushTimer) clearTimeout(flushTimer)
    flush()
    ws?.close()
    ws = null
    isConnected.value = false
  }

  function clear() {
    if (flushTimer) { clearTimeout(flushTimer); flushTimer = null }
    logs.value = []
    buf = []
    history = []
    bufferedCharacters = 0
    historyCharacters = 0
    truncated = false
  }

  return { logs, isConnected, connect, disconnect, clear }
}
