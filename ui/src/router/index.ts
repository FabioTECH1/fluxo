import { createRouter, createWebHistory } from 'vue-router';
import { useAuthStore } from '../stores/auth';
import Login from '../views/Login.vue';
import { dashboardRoutes } from './dashboard';

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/login', component: Login, meta: { title: 'Login' } },
    ...dashboardRoutes,
  ],
});

router.beforeEach((to) => {
  const auth = useAuthStore();
  auth.syncFromStorage();
  if (to.path !== '/login' && !auth.isAuthenticated) {
    return '/login';
  } else if (to.path === '/login' && auth.isAuthenticated) {
    return '/overview';
  }
});

router.afterEach((to) => {
  const title = to.meta.title as string;
  document.title = title ? `${title} — fluxo` : 'fluxo';
});
