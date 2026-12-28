import { lazy } from 'react'
import { Navigate } from 'react-router-dom'
import type { ModuleRoute } from '@/framework/router/types'

export const routes: ModuleRoute[] = [
  {
    path: 'system/sso-apps',
    component: () => <Navigate to="/system/settings?tab=sso" replace />,
    perm: 'sso:list',
    settings: {
      key: 'sso',
      group: 'security',
      title: 'plugin_sso.sso.settingsTitle',
      order: 200,
      component: lazy(() => import('./SsoAppsPage').then((m) => ({ default: m.SsoSection }))),
    },
  },
  {
    path: 'portal',
    component: lazy(() => import('./PortalPage')),
    perm: 'sso:portal',
    menu: { title: 'plugin_sso.sso.portal.menu', icon: 'LayoutGrid', order: 15, group: 'dashboard' },
  },
  {
    path: 'sso/authorize',
    component: lazy(() => import('./AuthorizePage')),
    perm: 'sso:portal',
    fullscreen: true,
    hidden: true,
  },
]
