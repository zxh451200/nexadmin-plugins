import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useAuth } from '@/framework/auth/useAuth'
import { api } from '@/framework/request/http'
import type { Page, PageQuery } from '@/framework/request/types'

export type TenantStatus = 'active' | 'suspended' | 'expired'

export interface TenantRow {
  id: string
  name: string
  domain: string
  packageId: string
  /** ISO 时间 */
  expireAt: string
  status: TenantStatus
  adminUsername: string
  /** 企业资料与租户独立品牌 */
  companyName: string
  contactName: string
  contactPhone: string
  contactEmail: string
  logoUrl: string
  /** 租户级额度覆盖：null / 缺省 = 沿用套餐，0 = 不限制 */
  maxUsers?: number | null
  maxRoles?: number | null
  maxStorageMb?: number | null
  /** 租户是否可用 AI（缺省 = 可用） */
  aiEnabled?: boolean
  /** AI 每日调用次数覆盖：null / 缺省 = 沿用套餐，0 = 不限制 */
  aiDailyQuota?: number | null
  createdAt: string
}

export interface TenantInput {
  name: string
  domain: string
  packageId: string
  expireAt: string
  status: string
  adminUsername: string
  /** 仅新建时有效：同时创建租户管理员（用户名 / 初始密码 / 邮箱） */
  createAdmin?: boolean
  /** 仅新建时提交；服务端只存哈希，不回显 */
  adminPassword?: string
  adminEmail?: string
  companyName?: string
  contactName?: string
  contactPhone?: string
  contactEmail?: string
  logoUrl?: string
  maxUsers?: number | null
  maxRoles?: number | null
  maxStorageMb?: number | null
  aiEnabled?: boolean
  aiDailyQuota?: number | null
}

/** GET /tenants/:id/usage；max* 为有效额度（租户覆盖优先，其次套餐），0 = 不限制 */
export interface TenantUsage {
  users: number
  maxUsers: number
  storageMB: number
  maxStorageMB: number
  roles: number
  maxRoles: number
  expireAt: string
  daysLeft: number
  /** 当日 AI 调用次数（缓存未命中/不可用时为 0） */
  aiUsedToday: number
}

/** 租户列表查询：keyword/status/packageId，后端 ListQuery 逐项对应 */
export interface TenantListQuery extends PageQuery {
  packageId?: string
}

const KEY = ['tenant'] as const

export function useTenants(query: TenantListQuery) {
  return useQuery({
    queryKey: [...KEY, 'list', query],
    queryFn: () => api.get<Page<TenantRow>>('/plugins/tenant/tenants', query),
    placeholderData: keepPreviousData,
  })
}

export function useTenantUsage(id: string, enabled = true) {
  return useQuery({
    queryKey: [...KEY, 'usage', id],
    queryFn: () => api.get<TenantUsage>(`/plugins/tenant/tenants/${id}/usage`, undefined, { silent: true }),
    enabled,
    staleTime: 30 * 1000,
  })
}

/** 批量用量：一次请求换取整页租户用量，替代逐行单查（N+1）。ids 为空时不发请求 */
export function useTenantUsages(ids: string[]) {
  const key = ids.join(',')
  return useQuery({
    queryKey: [...KEY, 'usages', key],
    queryFn: () => api.get<Record<string, TenantUsage>>('/plugins/tenant/tenants/usage', { ids: key }, { silent: true }),
    enabled: ids.length > 0,
    staleTime: 30 * 1000,
  })
}

function useInvalidate() {
  const qc = useQueryClient()
  return () => {
    void qc.invalidateQueries({ queryKey: KEY })
    void qc.invalidateQueries({ queryKey: ['profile'] })
    void qc.invalidateQueries({ queryKey: ['sysMenu'] })
    void useAuth.getState().fetchMe().catch(() => undefined)
  }
}

export function useSaveTenant() {
  const invalidate = useInvalidate()
  return useMutation({
    mutationFn: ({ id, body }: { id?: string; body: TenantInput }) =>
      id ? api.put<TenantRow>(`/plugins/tenant/tenants/${id}`, body) : api.post<TenantRow>('/plugins/tenant/tenants', body),
    onSuccess: invalidate,
  })
}

export function useRenewTenant() {
  const invalidate = useInvalidate()
  return useMutation({
    mutationFn: ({ id, expireAt }: { id: string; expireAt: string }) =>
      api.put<TenantRow>(`/plugins/tenant/tenants/${id}/renew`, { expireAt }),
    onSuccess: invalidate,
  })
}

export function useSetTenantStatus() {
  const invalidate = useInvalidate()
  return useMutation({
    mutationFn: ({ id, status }: { id: string; status: TenantStatus }) =>
      api.put<TenantRow>(`/plugins/tenant/tenants/${id}/status`, { status }),
    onSuccess: invalidate,
  })
}

/** POST /tenants/:id/admin/reset-password 的请求体 */
export interface ResetTenantAdminInput {
  username: string
  password: string
  email?: string
}

export function useResetTenantAdmin() {
  const invalidate = useInvalidate()
  return useMutation({
    mutationFn: ({ id, body }: { id: string; body: ResetTenantAdminInput }) =>
      api.post<null>(`/plugins/tenant/tenants/${id}/admin/reset-password`, body),
    onSuccess: invalidate,
  })
}

export function useDeleteTenants() {
  const invalidate = useInvalidate()
  return useMutation({
    mutationFn: (ids: string[]) => api.del<null>('/plugins/tenant/tenants', { ids: ids.join(',') }),
    onSuccess: invalidate,
  })
}
