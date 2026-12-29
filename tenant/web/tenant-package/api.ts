import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { useAuth } from '@/framework/auth/useAuth'
import { api } from '@/framework/request/http'
import type { Page, PageQuery } from '@/framework/request/types'

export interface TenantPackageRow {
  id: string
  name: string
  /** 绑定该套餐的租户数（后端列表/详情回填，不落库） */
  tenantCount: number
  /** true = 不限制菜单（忽略 menuIds），false = 仅允许 menuIds 中的菜单 */
  menuUnrestricted: boolean
  menuIds: string[]
  /** 0 表示不限制 */
  maxUsers: number
  /** 角色数上限，0 表示不限制 */
  maxRoles: number
  /** MB，0 表示不限制 */
  maxStorageMb: number
  /** AI 每日调用次数上限，0 表示不限制 */
  aiDailyQuota: number
  status: string
  remark?: string
  createdAt: string
}

export type TenantPackageInput = Omit<TenantPackageRow, 'id' | 'createdAt' | 'tenantCount'>

interface MenuNodeDto {
  id: string
  title: string
  children?: MenuNodeDto[]
}

export interface MenuOption {
  id: string
  label: string
  children?: MenuOption[]
}

/** GET /tenant-packages/:id/tenants 列表项 */
export interface PackageTenantRow {
  id: string
  name: string
  domain: string
  status: string
  expireAt: string
}

const KEY = ['tenantPkg'] as const

function useInvalidate() {
  const qc = useQueryClient()
  return () => {
    void qc.invalidateQueries({ queryKey: KEY })
    void qc.invalidateQueries({ queryKey: ['remote-select'] })
    void qc.invalidateQueries({ queryKey: ['profile'] })
    void qc.invalidateQueries({ queryKey: ['sysMenu'] })
    void useAuth.getState().fetchMe().catch(() => undefined)
  }
}

export function useTenantPackages(query: PageQuery) {
  return useQuery({
    queryKey: [...KEY, 'list', query],
    queryFn: () => api.get<Page<TenantPackageRow>>('/plugins/tenant/tenant-packages', query),
    placeholderData: keepPreviousData,
  })
}

/** GET /tenant-packages/:id/tenants?page=1&pageSize=10：查看套餐绑定的租户 */
export function usePackageTenants(id: string | null, page: number, pageSize: number) {
  return useQuery({
    queryKey: [...KEY, 'tenants', id, page, pageSize],
    queryFn: () => api.get<Page<PackageTenantRow>>(`/plugins/tenant/tenant-packages/${id}/tenants`, { page, pageSize }),
    enabled: !!id,
    placeholderData: keepPreviousData,
  })
}

export function useSaveTenantPackage() {
  const invalidate = useInvalidate()
  return useMutation({
    mutationFn: ({ id, body }: { id?: string; body: TenantPackageInput }) =>
      id ? api.put<TenantPackageRow>(`/plugins/tenant/tenant-packages/${id}`, body) : api.post<TenantPackageRow>('/plugins/tenant/tenant-packages', body),
    onSuccess: invalidate,
  })
}

export function useDeleteTenantPackages() {
  const invalidate = useInvalidate()
  return useMutation({
    mutationFn: (ids: string[]) => api.del<null>('/plugins/tenant/tenant-packages', { ids: ids.join(',') }),
    onSuccess: invalidate,
  })
}

/** 菜单树（标题为 i18n key 时翻译），供 TreeSelect 使用 */
export function useMenuOptions() {
  const { i18n } = useTranslation()
  return useQuery({
    queryKey: [...KEY, 'menus', i18n.language],
    queryFn: () => api.get<MenuNodeDto[]>('/menus/tree'),
    staleTime: 60 * 1000,
    select: (nodes) => {
      const walk = (list: MenuNodeDto[]): MenuOption[] =>
        list.map((n) => ({
          id: n.id,
          label: i18n.exists(n.title) ? i18n.getFixedT(i18n.language)(n.title) : n.title,
          children: n.children?.length ? walk(n.children) : undefined,
        }))
      return walk(nodes)
    },
  })
}
