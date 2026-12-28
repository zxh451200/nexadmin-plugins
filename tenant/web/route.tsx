import { lazy } from 'react'
import type { ModuleRoute } from '@/framework/router/types'

export const routes: ModuleRoute[] = [
  {
    path: 'tenant/list',
    component: lazy(() => import('./tenant/TenantPage')),
    perm: 'tenant:list',
    menu: { title: 'plugin_tenant.tenant.menu', icon: 'Building2', order: 10, group: 'tenant' },
  },
  {
    path: 'tenant/package',
    component: lazy(() => import('./tenant-package/TenantPackagePage')),
    perm: 'tenant:pkgList',
    menu: { title: 'plugin_tenant.tenantPkg.menu', icon: 'Package', order: 20, group: 'tenant' },
  },
  {
    path: 'tenant/self',
    component: lazy(() => import('./tenant-self/TenantSelfPage')),
    perm: 'tenant:selfView',
    menu: { title: 'plugin_tenant.tenantSelf.menu', icon: 'Building2', order: 30, group: 'tenant' },
  },
]
