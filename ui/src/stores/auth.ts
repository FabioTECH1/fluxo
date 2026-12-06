import { computed, ref } from 'vue';
import { defineStore } from 'pinia';

const TOKEN_KEY = 'fluxo_jwt';

export const useAuthStore = defineStore('auth', () => {
  const token = ref(localStorage.getItem(TOKEN_KEY) || '');
  const sessionEpoch = ref(0);

  const isAuthenticated = computed(() => !!token.value);

  const setToken = (value: string) => {
    sessionEpoch.value++;
    token.value = value;
    localStorage.setItem(TOKEN_KEY, value);
  };

  const clearToken = () => {
    sessionEpoch.value++;
    token.value = '';
    localStorage.removeItem(TOKEN_KEY);
  };

  const syncFromStorage = () => {
    const value = localStorage.getItem(TOKEN_KEY) || '';
    if (token.value !== value) {
      sessionEpoch.value++;
      token.value = value;
    }
  };

  return {
    token,
    sessionEpoch,
    isAuthenticated,
    setToken,
    clearToken,
    syncFromStorage,
  };
});
