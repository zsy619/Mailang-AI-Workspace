import { createRouter, createWebHistory } from 'vue-router'

import WorkspaceLayout from '@/layouts/WorkspaceLayout.vue'

declare module 'vue-router' {
  interface RouteMeta {
    title?: string
  }
}

export const router = createRouter({
  history: createWebHistory(),
  scrollBehavior: () => ({ top: 0 }),
  routes: [
    { path: '/', redirect: '/home' },
    {
      path: '/',
      component: WorkspaceLayout,
      children: [
        {
          path: 'home',
          name: 'home',
          component: () => import('@/features/home/HomeView.vue'),
          meta: { title: '首页' },
        },
        {
          path: 'bots',
          name: 'bots',
          component: () => import('@/features/bot/BotListView.vue'),
          meta: { title: 'Bot' },
        },
        {
          path: 'bots/create',
          name: 'bot-create',
          component: () => import('@/features/bot/BotCreateView.vue'),
          meta: { title: '新建 Bot' },
        },
        {
          path: 'bots/:id',
          name: 'bot-detail',
          component: () => import('@/features/bot/BotDetailView.vue'),
          meta: { title: 'Bot 详情' },
        },
        {
          path: 'chats',
          name: 'chats',
          component: () => import('@/features/chat/ChatListView.vue'),
          meta: { title: '对话' },
        },
        {
          path: 'chats/:id',
          name: 'chat',
          component: () => import('@/features/chat/ChatView.vue'),
          meta: { title: '对话' },
        },
        {
          path: 'spaces',
          name: 'spaces',
          component: () => import('@/features/space/SpaceView.vue'),
          meta: { title: '空间' },
        },
        {
          path: 'spaces/:id',
          name: 'space-detail',
          component: () => import('@/features/space/SpaceDetailView.vue'),
          meta: { title: '空间详情' },
        },
        {
          path: 'settings/models',
          name: 'settings-models',
          component: () => import('@/features/settings/ModelsView.vue'),
          meta: { title: '模型设置' },
        },
        {
          path: 'settings/skills',
          name: 'settings-skills',
          component: () => import('@/features/skill/SkillView.vue'),
          meta: { title: 'Skill' },
        },
        {
          path: 'settings/profile',
          name: 'settings-profile',
          component: () => import('@/features/settings/ProfileView.vue'),
          meta: { title: '个人设置' },
        },
        {
          path: 'settings/maintenance',
          name: 'settings-maintenance',
          component: () => import('@/features/settings/MaintenanceView.vue'),
          meta: { title: '数据维护' },
        },
      ],
    },
    { path: '/:pathMatch(.*)*', redirect: '/home' },
  ],
})

router.afterEach((to) => {
  document.title = to.meta.title ? `${to.meta.title} · 麦浪 AI Workspace` : '麦浪 AI Workspace'
})
