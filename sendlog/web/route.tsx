import { lazy } from 'react'
import type { ModuleRoute } from '@/framework/router/types'

export const routes: ModuleRoute[] = [
  {
    path: 'monitor/send-log',
    component: lazy(() => import('./SendLogPage')),
    perm: 'sendlog:list',
    menu: { title: 'plugin_sendlog.sendlog.menu', icon: 'Send', order: 70, group: 'monitor' },
  },
]
