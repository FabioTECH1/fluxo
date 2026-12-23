import { createRouter, createWebHistory } from 'vue-router'
import { dashboardRoutes } from '@fluxo/router/dashboard'

// The same view tree runs under /demo, without the real login page.
export const demoRouter = createRouter({
  history: createWebHistory('/demo'),
  routes: [
    ...dashboardRoutes,
    { path: '/login', component: { render: () => null } },
    { path: '/:pathMatch(.*)*', redirect: '/overview' },
  ],
})

// The shared API client uses this router for redirects in the demo build.
export { demoRouter as router }

demoRouter.beforeEach(to => {
  if (to.path === '/login') {
    localStorage.removeItem('fluxo_jwt')
    window.location.assign('/')
    return false
  }
})

demoRouter.afterEach((to) => {
  const title = to.meta.title as string
  document.title = title ? `${title} — Fluxo` : 'Fluxo'
})
