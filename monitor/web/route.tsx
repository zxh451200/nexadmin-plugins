import { lazy } from 'react'
import type { ModuleRoute } from '@/framework/router/types'

export const routes: ModuleRoute[] = [
  {
    path: 'monitor/server',
    component: lazy(() => import('./server-monitor/ServerMonitorPage')),
    perm: 'monitor:serverList',
    platform: true,
    menu: { title: 'plugin_monitor.serverMonitor.menu', icon: 'Cpu', order: 40, group: 'monitor' },
  },
  {
    path: 'monitor/cache',
    component: lazy(() => import('./cache-monitor/CacheMonitorPage')),
    perm: 'monitor:cacheList',
    platform: true,
    menu: { title: 'plugin_monitor.cacheMonitor.menu', icon: 'Database', order: 50, group: 'monitor' },
  },
  {
    path: 'monitor/api',
    component: lazy(() => import('./api-monitor/ApiMonitorPage')),
    perm: 'monitor:apiList',
    platform: true,
    menu: { title: 'plugin_monitor.apiMonitor.menu', icon: 'Gauge', order: 60, group: 'monitor' },
  },
]
