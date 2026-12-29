import { useEffect, useMemo, useState } from 'react'
import { zodResolver } from '@hookform/resolvers/zod'
import { useQuery } from '@tanstack/react-query'
import { Ban, CalendarClock, CircleCheck, CircleSlash, KeyRound, Pencil, Plus, Trash2 } from 'lucide-react'
import i18n from 'i18next'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { z } from 'zod'
import { Can } from '@/framework/auth/Can'
import { usePermission } from '@/framework/auth/usePermission'
import { useConfirm } from '@/framework/components/ConfirmDialog'
import { pageAfterDelete } from '@/framework/hooks/page-fallback'
import { useHeaderSort } from '@/framework/hooks/use-header-sort'
import { DataTable, type Column } from '@/framework/components/DataTable'
import { DatePicker } from '@/framework/components/DatePicker'
import { DictSelect } from '@/framework/components/DictSelect'
import { OptionPicker } from '@/framework/components/OptionPicker'
import { DictTag } from '@/framework/components/DictTag'
import { FilterBar } from '@/framework/components/FilterBar'
import { FormGrid, FormGridFull, FormLayout, FormSection } from '@/framework/components/FormLayout'
import { ImageUrlField } from '@/framework/components/ImageUrlField'
import { PageContainer, PageHeader } from '@/framework/components/PageHeader'
import { RemoteSelect } from '@/framework/components/RemoteSelect'
import { ResponsiveDialog } from '@/framework/components/ResponsiveDialog'
import { RowActions, type RowActionItem } from '@/framework/components/RowActions'
import { SwitchField } from '@/framework/components/SwitchField'
import { hasActiveFilterValues } from '@/framework/components/table/use-client-filter'
import { api } from '@/framework/request/http'
import { Badge } from '@/framework/ui/badge'
import { Button } from '@/framework/ui/button'
import { Form, FormControl, FormDescription, FormField, FormItem, FormLabel, FormMessage } from '@/framework/ui/form'
import { Input } from '@/framework/ui/input'
import {
  useDeleteTenants,
  useRenewTenant,
  useResetTenantAdmin,
  useSaveTenant,
  useSetTenantStatus,
  useTenantUsages,
  useTenants,
  type TenantRow,
} from './api'
import { daysUntil, ExpireBadge, TenantUsageCell } from './TenantUsage'

const quota = z.number().int().min(0).nullable()
// 与后端 modules/system/tenant/domain.go NormalizeDomain 对齐
const DOMAIN_LABEL = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/
const RESERVED_SUFFIXES = ['localhost', 'local', 'localdomain', 'internal', 'invalid', 'test', 'example', 'lan', 'home.arpa', 'onion']
const RESERVED_APEX = ['example.com', 'example.net', 'example.org']
const isReservedDomain = (d: string) =>
  RESERVED_SUFFIXES.some((s) => d === s || d.endsWith(`.${s}`)) ||
  RESERVED_APEX.some((a) => d === a || d.endsWith(`.${a}`))
/** 与后端 validLogoURL 对齐：站内绝对路径或带 host 的 http(s) 绝对地址 */
const isValidLogoUrl = (raw: string) => {
  const s = raw.trim()
  if (!s) return true
  if (s.startsWith('//')) return false
  if (s.startsWith('/')) return true
  if (!/^https?:\/\//i.test(s)) return false
  try {
    return !!new URL(s).host
  } catch {
    return false
  }
}

const schema = z
  .object({
    isNew: z.boolean(),
    name: z.string().trim().min(1).max(100),
    domain: z
      .string()
      .trim()
      .min(1)
      .max(255)
      .superRefine((raw, ctx) => {
        const d = raw.toLowerCase().replace(/\.$/, '')
        if (!d || d.length > 253 || /[ \t/:@?#*_]/.test(d)) {
          ctx.addIssue({ code: 'custom', message: i18n.t('plugin_tenant.tenant.err.domain') })
          return
        }
        const labels = d.split('.')
        if (labels.length < 2 || labels.some((l) => !DOMAIN_LABEL.test(l))) {
          ctx.addIssue({ code: 'custom', message: i18n.t('plugin_tenant.tenant.err.domain') })
          return
        }
        if (/^\d+$/.test(labels[labels.length - 1]) || isReservedDomain(d)) {
          ctx.addIssue({ code: 'custom', message: i18n.t('plugin_tenant.tenant.err.domainReserved') })
        }
      }),
    packageId: z.string().min(1),
    expireAt: z.string().min(1),
    status: z.string().min(1),
    companyName: z.string().trim().max(200),
    contactName: z.string().trim().max(100),
    contactPhone: z.string().trim().max(40),
    contactEmail: z.string().trim().max(200).superRefine((v, ctx) => {
      if (v && !/^[^@\s]+@[^@\s]+$/.test(v)) ctx.addIssue({ code: 'custom', message: i18n.t('plugin_tenant.tenant.err.email') })
    }),
    logoUrl: z.string().trim().max(500).superRefine((v, ctx) => {
      if (!isValidLogoUrl(v)) ctx.addIssue({ code: 'custom', message: i18n.t('plugin_tenant.tenant.err.logo') })
    }),
    maxUsers: quota,
    maxRoles: quota,
    maxStorageMb: quota,
    aiEnabled: z.boolean(),
    aiDailyQuota: quota,
    createAdmin: z.boolean(),
    adminUsername: z.string().trim().max(64),
    adminPassword: z.string().max(72).optional(),
    adminEmail: z.string().trim().max(100).optional(),
  })
  .superRefine((v, ctx) => {
    if (!v.isNew || !v.createAdmin) return
    if (!/^[A-Za-z0-9_.@-]{2,64}$/.test(v.adminUsername)) ctx.addIssue({ code: 'custom', path: ['adminUsername'], message: i18n.t('plugin_tenant.tenant.err.username') })
    if (!v.adminPassword) ctx.addIssue({ code: 'custom', path: ['adminPassword'], message: i18n.t('plugin_tenant.tenant.err.password') })
    if (v.adminEmail && !/^[^@\s]+@[^@\s]+$/.test(v.adminEmail)) ctx.addIssue({ code: 'custom', path: ['adminEmail'], message: i18n.t('plugin_tenant.tenant.err.email') })
  })
type FormValues = z.infer<typeof schema>

const resetSchema = z
  .object({
    username: z.string().trim(),
    password: z.string().max(72),
    email: z.string().trim().max(100),
  })
  .superRefine((v, ctx) => {
    if (!/^[A-Za-z0-9_.@-]{2,64}$/.test(v.username)) ctx.addIssue({ code: 'custom', path: ['username'], message: i18n.t('plugin_tenant.tenant.err.username') })
    if (!v.password) ctx.addIssue({ code: 'custom', path: ['password'], message: i18n.t('plugin_tenant.tenant.err.password') })
    else if (v.password.length > 72) ctx.addIssue({ code: 'custom', path: ['password'], message: i18n.t('plugin_tenant.tenant.err.passwordMax') })
    if (v.email && !/^[^@\s]+@[^@\s]+$/.test(v.email)) ctx.addIssue({ code: 'custom', path: ['email'], message: i18n.t('plugin_tenant.tenant.err.email') })
  })
type ResetValues = z.infer<typeof resetSchema>

const packageLabel = (p: { name: string; status?: string }, disabledSuffix: string) =>
  p.status === '0' ? `${p.name}${disabledSuffix}` : p.name

const dateOnly = (d: Date) =>
  `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
const yearsFromNow = (base: Date, years: number) => {
  const d = new Date(base)
  d.setFullYear(d.getFullYear() + years)
  return dateOnly(d)
}

const empty = (): FormValues => ({
  isNew: true,
  name: '',
  domain: '',
  packageId: '',
  expireAt: yearsFromNow(new Date(), 1),
  status: 'active',
  companyName: '',
  contactName: '',
  contactPhone: '',
  contactEmail: '',
  logoUrl: '',
  maxUsers: null,
  maxRoles: null,
  maxStorageMb: null,
  aiEnabled: true,
  aiDailyQuota: null,
  createAdmin: true,
  adminUsername: '',
  adminPassword: '',
  adminEmail: '',
})

export default function TenantPage() {
  const { t, i18n } = useTranslation()
  const { has } = usePermission()
  const confirm = useConfirm()
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(10)
  // 表头排序：与筛选分开存；默认最新在前（与后端回退一致）
  const { sort, desc, sortProp } = useHeaderSort('created_at', true, () => setPage(1))
  // 状态/套餐是多选数组，搜索时 join 成 CSV（后端按 IN 收窄）
  const [draft, setDraft] = useState<{ keyword: string; status: string[]; packageId: string[] }>({ keyword: '', status: [], packageId: [] })
  const [filters, setFilters] = useState<{ keyword?: string; status?: string; packageId?: string }>({})
  const [selected, setSelected] = useState<string[]>([])
  const [editing, setEditing] = useState<TenantRow | null>(null)
  const [open, setOpen] = useState(false)
  const [renewing, setRenewing] = useState<TenantRow | null>(null)
  const [renewDate, setRenewDate] = useState('')
  const [resetting, setResetting] = useState<TenantRow | null>(null)

  const { data, isLoading, isError, isFetching, refetch } = useTenants({
    page,
    pageSize,
    keyword: filters.keyword || undefined,
    status: filters.status,
    packageId: filters.packageId,
    sort,
    desc,
  })
  const pageIds = useMemo(() => (data?.list ?? []).map((r) => r.id), [data?.list])
  const usages = useTenantUsages(pageIds)

  const save = useSaveTenant()
  const renew = useRenewTenant()
  const setStatus = useSetTenantStatus()
  const resetAdmin = useResetTenantAdmin()
  const del = useDeleteTenants()

  // 含已停用套餐：存量租户可能仍绑定在下架套餐上，筛选/表格/编辑回显都要能解析
  const pkgs = useQuery({
    queryKey: ['tenant', 'pkg-options', 'includeDisabled'],
    queryFn: () => api.get<{ id: string; name: string; status: string }[]>('/plugins/tenant/tenant-packages/options?includeDisabled=true'),
    staleTime: 60 * 1000,
  })
  const suffix = t('plugin_tenant.tenant.pkgDisabled')
  const pkgName = useMemo(
    () => new Map((pkgs.data ?? []).map((p) => [p.id, packageLabel(p, suffix)])),
    [pkgs.data, suffix],
  )
  const initialPkgOptions = useMemo(() => {
    if (!editing?.packageId) return []
    const p = pkgs.data?.find((x) => x.id === editing.packageId)
    return p ? [{ value: p.id, label: packageLabel(p, suffix) }] : []
  }, [editing?.packageId, pkgs.data, suffix])

  const form = useForm<FormValues>({ resolver: zodResolver(schema), defaultValues: empty() })
  const resetForm = useForm<ResetValues>({
    resolver: zodResolver(resetSchema),
    defaultValues: { username: '', password: '', email: '' },
  })
  useEffect(() => {
    if (!open) return
    form.reset(
      editing
        ? {
            isNew: false,
            name: editing.name,
            domain: editing.domain,
            packageId: editing.packageId,
            expireAt: editing.expireAt,
            status: editing.status,
            companyName: editing.companyName ?? '',
            contactName: editing.contactName ?? '',
            contactPhone: editing.contactPhone ?? '',
            contactEmail: editing.contactEmail ?? '',
            logoUrl: editing.logoUrl ?? '',
            maxUsers: editing.maxUsers ?? null,
            maxRoles: editing.maxRoles ?? null,
            maxStorageMb: editing.maxStorageMb ?? null,
            aiEnabled: editing.aiEnabled ?? true,
            aiDailyQuota: editing.aiDailyQuota ?? null,
            createAdmin: false,
            adminUsername: editing.adminUsername,
            adminPassword: '',
            adminEmail: '',
          }
        : empty(),
    )
  }, [open, editing, form])

  const fail = (e: unknown) => toast.error(e instanceof Error ? e.message : t('common.operateFailed'))
  const openForm = (row: TenantRow | null) => {
    setEditing(row)
    setOpen(true)
  }

  const openResetAdmin = (row: TenantRow) => {
    resetForm.reset({ username: row.adminUsername ?? '', password: '', email: '' })
    setResetting(row)
  }
  const submitResetAdmin = resetForm.handleSubmit(async ({ username, password, email }) => {
    if (!resetting) return
    try {
      await resetAdmin.mutateAsync({
        id: resetting.id,
        body: { username, password, email: email || undefined },
      })
      toast.success(t('plugin_tenant.tenant.resetAdminSuccess'))
      setResetting(null)
    } catch (e) {
      fail(e)
    }
  })

  const submit = form.handleSubmit(async ({ isNew, ...body }) => {
    try {
      // 初始密码只在新建且勾选“同时创建管理员”时提交；编辑时不带管理员相关字段
      const payload =
        isNew && body.createAdmin
          ? body
          : { ...body, createAdmin: false, adminPassword: undefined, adminEmail: undefined, adminUsername: isNew ? '' : (editing?.adminUsername ?? '') }
      await save.mutateAsync({ id: editing?.id, body: payload })
      toast.success(t('common.operateSuccess'))
      setOpen(false)
    } catch (e) {
      fail(e)
    }
  })

  const openRenew = (row: TenantRow) => {
    const base = new Date(row.expireAt) > new Date() ? new Date(row.expireAt) : new Date()
    setRenewDate(yearsFromNow(base, 1))
    setRenewing(row)
  }
  const submitRenew = async () => {
    if (!renewing || !renewDate) return
    try {
      await renew.mutateAsync({ id: renewing.id, expireAt: renewDate })
      toast.success(t('common.operateSuccess'))
      setRenewing(null)
    } catch (e) {
      fail(e)
    }
  }

  const toggleStatus = async (row: TenantRow) => {
    const suspend = row.status === 'active'
    if (suspend && !(await confirm({ destructive: true, description: t('plugin_tenant.tenant.suspendConfirm', { name: row.name }) }))) return
    try {
      await setStatus.mutateAsync({ id: row.id, status: suspend ? 'suspended' : 'active' })
      toast.success(t('common.operateSuccess'))
    } catch (e) {
      fail(e)
    }
  }

  const expireTenant = async (row: TenantRow) => {
    if (!(await confirm({ destructive: true, description: t('plugin_tenant.tenant.expireConfirm', { name: row.name }) }))) return
    try {
      await setStatus.mutateAsync({ id: row.id, status: 'expired' })
      toast.success(t('common.operateSuccess'))
    } catch (e) {
      fail(e)
    }
  }

  const remove = async (ids: string[]) => {
    if (!(await confirm({ destructive: true, description: t('plugin_tenant.tenant.deleteConfirm', { count: ids.length }) }))) return
    try {
      const rows = data?.list ?? []
      const removed = rows.filter((r) => ids.includes(r.id)).length
      await del.mutateAsync(ids)
      setPage(pageAfterDelete(page, rows.length, removed))
      toast.success(t('common.operateSuccess'))
      setSelected((s) => s.filter((id) => !ids.includes(id)))
    } catch (e) {
      fail(e)
    }
  }

  // 与服务端 StateAt 对齐：status=active 但已过到期日时不应同时显示「正常」与「已过期 X 天」
  const statusTag = (r: TenantRow) =>
    r.status === 'active' && daysUntil(r.expireAt) < 0 ? (
      <Badge variant="destructive">{t('plugin_tenant.tenant.expired')}</Badge>
    ) : (
      <DictTag dict="tenant_status" value={r.status} />
    )

  const columns: Column<TenantRow>[] = [
    { key: 'name', title: t('plugin_tenant.tenant.name'), sortKey: 'name', mobile: 'title' },
    {
      key: 'domain',
      title: t('plugin_tenant.tenant.domain'),
      sortKey: 'domain',
      mobile: 'sub',
      // break-all 在 nowrap 单元格里是死代码：改 truncate + title
      render: (r) => {
        const packageName = pkgName.get(r.packageId) ?? r.packageId
        return r.domain ? (
          <>
            <span className="num hidden max-w-[14rem] truncate md:block" title={r.domain}>
              {r.domain}
            </span>
            <span className="num block truncate md:hidden" title={`${r.domain} · ${packageName}`}>
              {r.domain}
              <span className="mx-1.5 text-muted-foreground">·</span>
              {packageName}
            </span>
          </>
        ) : (
          <>
            <span className="hidden text-muted-foreground md:inline">-</span>
            <span className="block truncate text-muted-foreground md:hidden">- · {packageName}</span>
          </>
        )
      },
    },
    {
      key: 'packageId',
      title: t('plugin_tenant.tenant.package'),
      mobile: 'hidden',
      // 套餐被删/未加载时兜底显示原始 id：截断 + 悬停看全量
      render: (r) => {
        const name = pkgName.get(r.packageId)
        if (name) return name
        return (
          <span className="num block max-w-[10rem] truncate text-muted-foreground" title={r.packageId}>
            {r.packageId}
          </span>
        )
      },
    },
    {
      key: 'expireAt',
      title: t('plugin_tenant.tenant.expireAt'),
      sortKey: 'expire_at',
      mobile: 'sub',
      render: (r) => (
        <div className="flex items-center gap-1.5 md:flex-col md:items-start md:gap-1">
          {/* 到期是日期概念：本地化日期，不显示原始 ISO（也不会被时区偏移带偏一天） */}
          <span className="num whitespace-nowrap">{new Date(r.expireAt).toLocaleDateString(i18n.language)}</span>
          <ExpireBadge expireAt={r.expireAt} status={r.status} />
          <span className="shrink-0 md:hidden">{statusTag(r)}</span>
        </div>
      ),
    },
    { key: 'usage', title: t('plugin_tenant.tenant.usage.title'), mobile: 'hidden', render: (r) => <TenantUsageCell id={r.id} usage={usages.data?.[r.id]} /> },
    { key: 'status', title: t('common.status'), mobile: 'hidden', render: (r) => statusTag(r) },
    { key: 'adminUsername', title: t('plugin_tenant.tenant.adminUsername'), mobile: 'hidden' },
    { key: 'createdAt', title: t('common.createdAt'), sortKey: 'created_at', mobile: 'hidden', render: (r) => <span className="num">{new Date(r.createdAt).toLocaleString(i18n.language)}</span> },
  ]

  const isNew = !editing
  const createAdmin = form.watch('createAdmin')

  return (
    <PageContainer>
      <PageHeader title={t('plugin_tenant.tenant.title')} description={t('plugin_tenant.tenant.description')} />

      <FilterBar
        onSearch={() => {
          setPage(1)
          setFilters({
            keyword: draft.keyword || undefined,
            status: draft.status.length ? draft.status.join(',') : undefined,
            packageId: draft.packageId.length ? draft.packageId.join(',') : undefined,
          })
        }}
        onReset={() => {
          setDraft({ keyword: '', status: [], packageId: [] })
          setFilters({})
          setPage(1)
        }}
      >
        <Input
          className="md:w-64"
          value={draft.keyword}
          onChange={(e) => setDraft((d) => ({ ...d, keyword: e.target.value }))}
          placeholder={t('plugin_tenant.tenant.searchPlaceholder')}
          aria-label={t('common.keyword')}
        />
        <DictSelect
          className="md:w-44"
          dict="tenant_status"
          multiple
          value={draft.status}
          onChange={(v) => setDraft((d) => ({ ...d, status: v }))}
          placeholder={t('common.status')}
        />
        {/* 按套餐筛：后端 ListTenants 一直支持 packageId，界面上从来没有入口 */}
        <OptionPicker
          title={t('plugin_tenant.tenant.package')}
          value={draft.packageId}
          onChange={(v) => setDraft((d) => ({ ...d, packageId: v }))}
          options={(pkgs.data ?? []).map((p) => ({ value: p.id, label: packageLabel(p, suffix) }))}
          className="md:w-44"
          placeholder={t('plugin_tenant.tenant.package')}
        />
      </FilterBar>

      <DataTable<TenantRow>
        sort={sortProp}
        toolbar={
          <Can perm="tenant:create">
            <Button type="button" onClick={() => openForm(null)}>
              <Plus aria-hidden="true" />
              {t('common.add')}
            </Button>
          </Can>
        }
        columns={columns}
        mobileDense
        data={data?.list ?? []}
        rowKey="id"
        loading={isLoading}
        isError={isError}
        onRetry={() => refetch()}
        retrying={isFetching}
        hasFilters={hasActiveFilterValues(filters)}
        columnSettingsKey="tenant"
        pagination={{
          page,
          pageSize,
          total: data?.total ?? 0,
          onChange: (p, s) => {
            setPage(p)
            setPageSize(s)
          },
        }}
        selection={{ selected, onChange: setSelected }}
        batchActions={(ids) => (
          <Can perm="tenant:delete">
            <Button type="button" variant="destructive" size="sm" onClick={() => remove(ids)}>
              <Trash2 className="me-1 h-4 w-4" aria-hidden="true" />
              {t('common.delete')}
            </Button>
          </Can>
        )}
        rowActions={(row) => {
          const actions: RowActionItem[] = []
          if (has('tenant:update') && row?.id) {
            actions.push({ key: 'edit', label: t('common.edit'), icon: <Pencil className="h-4 w-4" aria-hidden="true" />, onSelect: () => openForm(row) })
            actions.push({ key: 'renew', label: t('plugin_tenant.tenant.renew'), icon: <CalendarClock className="h-4 w-4" aria-hidden="true" />, onSelect: () => openRenew(row) })
            actions.push({ key: 'resetAdmin', label: t('plugin_tenant.tenant.resetAdmin'), icon: <KeyRound className="h-4 w-4" aria-hidden="true" />, onSelect: () => openResetAdmin(row) })
            if (row.status === 'active') {
              actions.push({ key: 'suspend', label: t('plugin_tenant.tenant.suspend'), icon: <Ban className="h-4 w-4 text-warning" aria-hidden="true" />, onSelect: () => void toggleStatus(row) })
              actions.push({ key: 'expire', label: t('plugin_tenant.tenant.expire'), icon: <CircleSlash className="h-4 w-4 text-destructive" aria-hidden="true" />, onSelect: () => void expireTenant(row) })
            } else {
              actions.push({ key: 'resume', label: t('plugin_tenant.tenant.resume'), icon: <CircleCheck className="h-4 w-4 text-success" aria-hidden="true" />, onSelect: () => void toggleStatus(row) })
            }
          }
          if (has('tenant:delete')) {
            actions.push({ key: 'delete', label: t('common.delete'), icon: <Trash2 className="h-4 w-4 text-destructive" aria-hidden="true" />, onSelect: () => void remove([row.id]), destructive: true })
          }
          return <RowActions actions={actions} primaryKey="edit" />
        }}
      />

      <ResponsiveDialog
        open={open}
        onOpenChange={setOpen}
        size="lg"
        side="right"
        title={editing ? t('plugin_tenant.tenant.edit') : t('plugin_tenant.tenant.create')}
        footer={
          <>
            <Button type="button" variant="outline" onClick={() => setOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button type="submit" form="tenant-form" disabled={save.isPending}>
              {t('common.save')}
            </Button>
          </>
        }
      >
        <Form {...form}>
          <FormLayout id="tenant-form" onSubmit={submit}>
            <FormSection title={t('plugin_tenant.tenant.basicInfo')}>
              <FormGrid cols={1}>
                <FormField
                  control={form.control}
                  name="name"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('plugin_tenant.tenant.name')}</FormLabel>
                      <FormControl>
                        <Input {...field} />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name="domain"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('plugin_tenant.tenant.domain')}</FormLabel>
                      <FormControl>
                        <Input {...field} placeholder="acme.example.com" inputMode="url" />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name="packageId"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('plugin_tenant.tenant.package')}</FormLabel>
                      <FormControl>
                        <RemoteSelect
                          url="/plugins/tenant/tenant-packages/options?includeDisabled=true"
                          value={field.value}
                          onChange={field.onChange}
                          allowClear={false}
                          initialOptions={initialPkgOptions}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name="expireAt"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('plugin_tenant.tenant.expireAt')}</FormLabel>
                      <FormControl>
                        <DatePicker value={field.value} onChange={field.onChange} allowClear={false} />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormGridFull>
                  <FormField
                    control={form.control}
                    name="status"
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('common.status')}</FormLabel>
                        <FormControl>
                          <DictSelect dict="tenant_status" value={field.value} onChange={field.onChange} allowClear={false} />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                </FormGridFull>
              </FormGrid>
            </FormSection>
            <FormSection title={t('plugin_tenant.tenant.companyInfo')} description={t('plugin_tenant.tenant.companyInfoHint')}>
              <FormGrid cols={1}>
                <FormField
                  control={form.control}
                  name="companyName"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('plugin_tenant.tenant.company.companyName')}</FormLabel>
                      <FormControl>
                        <Input {...field} />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name="contactName"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('plugin_tenant.tenant.company.contactName')}</FormLabel>
                      <FormControl>
                        <Input {...field} autoComplete="name" />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name="contactPhone"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('plugin_tenant.tenant.company.contactPhone')}</FormLabel>
                      <FormControl>
                        <Input {...field} type="tel" autoComplete="tel" />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name="contactEmail"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('plugin_tenant.tenant.company.contactEmail')}</FormLabel>
                      <FormControl>
                        <Input {...field} type="email" autoComplete="email" />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormGridFull>
                  <FormField
                    control={form.control}
                    name="logoUrl"
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('plugin_tenant.tenant.company.logo')}</FormLabel>
                        <FormControl>
                          <ImageUrlField
                            value={field.value}
                            onChange={field.onChange}
                            title={t('plugin_tenant.tenant.company.logo')}
                            hint={t('plugin_tenant.tenant.company.logoHint')}
                            placeholder="/uploads/logo.png"
                            previewBelow
                            aria-label={t('plugin_tenant.tenant.company.logo')}
                            aria-invalid={!!form.formState.errors.logoUrl}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                </FormGridFull>
              </FormGrid>
            </FormSection>
            <FormSection title={t('plugin_tenant.tenant.quotaInfo')} description={t('plugin_tenant.tenant.quotaHint')}>
              <FormGrid cols={1}>
                <FormField
                  control={form.control}
                  name="maxUsers"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('plugin_tenant.tenantPkg.maxUsers')}</FormLabel>
                      <FormControl>
                        <Input
                          type="number"
                          inputMode="numeric"
                          min={0}
                          value={field.value ?? ''}
                          placeholder={t('plugin_tenant.tenant.quotaInherit')}
                          onChange={(e) => field.onChange(e.target.value === '' || Number.isNaN(e.target.valueAsNumber) ? null : e.target.valueAsNumber)}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name="maxRoles"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('plugin_tenant.tenantPkg.maxRoles')}</FormLabel>
                      <FormControl>
                        <Input
                          type="number"
                          inputMode="numeric"
                          min={0}
                          value={field.value ?? ''}
                          placeholder={t('plugin_tenant.tenant.quotaInherit')}
                          onChange={(e) => field.onChange(e.target.value === '' || Number.isNaN(e.target.valueAsNumber) ? null : e.target.valueAsNumber)}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={form.control}
                  name="maxStorageMb"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('plugin_tenant.tenantPkg.maxStorageMb')}</FormLabel>
                      <FormControl>
                        <Input
                          type="number"
                          inputMode="numeric"
                          min={0}
                          value={field.value ?? ''}
                          placeholder={t('plugin_tenant.tenant.quotaInherit')}
                          onChange={(e) => field.onChange(e.target.value === '' || Number.isNaN(e.target.valueAsNumber) ? null : e.target.valueAsNumber)}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </FormGrid>
            </FormSection>
            <FormSection title={t('plugin_tenant.tenant.aiInfo')}>
              <SwitchField control={form.control} name="aiEnabled" label={t('plugin_tenant.tenant.aiEnabled')} description={t('plugin_tenant.tenant.aiEnabledHint')} />
              <FormField
                control={form.control}
                name="aiDailyQuota"
                render={({ field }) => (
                  <FormItem>
                    <div className="flex items-center justify-between gap-3">
                      <div className="min-w-0">
                        <FormLabel>{t('plugin_tenant.tenantPkg.aiDailyQuota')}</FormLabel>
                        <FormDescription>{t('plugin_tenant.tenant.quotaHint')}</FormDescription>
                      </div>
                      <FormControl>
                        <Input
                          className="w-40"
                          type="number"
                          inputMode="numeric"
                          min={0}
                          value={field.value ?? ''}
                          placeholder={t('plugin_tenant.tenant.quotaInherit')}
                          onChange={(e) => field.onChange(e.target.value === '' || Number.isNaN(e.target.valueAsNumber) ? null : e.target.valueAsNumber)}
                        />
                      </FormControl>
                    </div>
                    <FormMessage />
                  </FormItem>
                )}
              />
            </FormSection>
            <FormSection title={t('plugin_tenant.tenant.adminInfo')}>
              {isNew ? (
                <>
                  <SwitchField control={form.control} name="createAdmin" label={t('plugin_tenant.tenant.createAdmin')} description={t('plugin_tenant.tenant.createAdminHint')} />
                  {createAdmin ? (
                    <FormGrid>
                      <FormGridFull>
                        <FormField
                          control={form.control}
                          name="adminUsername"
                          render={({ field }) => (
                            <FormItem>
                              <FormLabel>{t('plugin_tenant.tenant.adminUsername')}</FormLabel>
                              <FormControl>
                                <Input {...field} autoComplete="off" />
                              </FormControl>
                              <FormMessage />
                            </FormItem>
                          )}
                        />
                      </FormGridFull>
                      <FormField
                        control={form.control}
                        name="adminPassword"
                        render={({ field }) => (
                          <FormItem>
                            <FormLabel>{t('plugin_tenant.tenant.adminPassword')}</FormLabel>
                            <FormControl>
                              <Input {...field} type="password" autoComplete="new-password" />
                            </FormControl>
                            <FormDescription>{t('plugin_tenant.tenant.adminPasswordHint')}</FormDescription>
                            <FormMessage />
                          </FormItem>
                        )}
                      />
                      <FormField
                        control={form.control}
                        name="adminEmail"
                        render={({ field }) => (
                          <FormItem>
                            <FormLabel>{t('plugin_tenant.tenant.adminEmail')}</FormLabel>
                            <FormControl>
                              <Input {...field} type="email" autoComplete="off" />
                            </FormControl>
                            <FormMessage />
                          </FormItem>
                        )}
                      />
                    </FormGrid>
                  ) : null}
                </>
              ) : (
                <div className="flex flex-col gap-1.5">
                  <span className="text-sm font-medium text-foreground">{t('plugin_tenant.tenant.adminUsername')}</span>
                  {editing?.adminUsername ? (
                    <div className="flex items-center rounded-md border border-border bg-muted/40 px-3 py-2">
                      <code className="font-mono text-sm text-foreground">{editing.adminUsername}</code>
                    </div>
                  ) : (
                    <div className="flex items-center rounded-md border border-dashed border-border px-3 py-2 text-sm text-muted-foreground">
                      {t('plugin_tenant.tenant.adminNone')}
                    </div>
                  )}
                  <p className="text-xs text-muted-foreground">{t('plugin_tenant.tenant.adminLockedHint')}</p>
                </div>
              )}
            </FormSection>
          </FormLayout>
        </Form>
      </ResponsiveDialog>

      <ResponsiveDialog
        open={!!renewing}
        onOpenChange={(o) => !o && setRenewing(null)}
        size="sm"
        title={t('plugin_tenant.tenant.renew')}
        description={renewing?.name}
        footer={
          <>
            <Button type="button" variant="outline" onClick={() => setRenewing(null)}>
              {t('common.cancel')}
            </Button>
            <Button type="button" disabled={renew.isPending || !renewDate} onClick={submitRenew}>
              {t('common.confirm')}
            </Button>
          </>
        }
      >
        <div className="flex flex-col gap-2">
          <span className="text-sm font-medium text-foreground">{t('plugin_tenant.tenant.newExpireAt')}</span>
          <DatePicker value={renewDate} onChange={setRenewDate} allowClear={false} />
        </div>
      </ResponsiveDialog>

      <ResponsiveDialog
        open={!!resetting}
        onOpenChange={(o) => !o && setResetting(null)}
        size="sm"
        title={t('plugin_tenant.tenant.resetAdmin')}
        description={resetting?.name}
        footer={
          <>
            <Button type="button" variant="outline" onClick={() => setResetting(null)}>
              {t('common.cancel')}
            </Button>
            <Button type="submit" form="tenant-reset-admin-form" disabled={resetAdmin.isPending}>
              {t('common.confirm')}
            </Button>
          </>
        }
      >
        <Form {...resetForm}>
          <FormLayout id="tenant-reset-admin-form" onSubmit={submitResetAdmin}>
            <FormField
              control={resetForm.control}
              name="username"
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('plugin_tenant.tenant.adminUsername')}</FormLabel>
                  <FormControl>
                    <Input {...field} autoComplete="off" />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={resetForm.control}
              name="password"
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('plugin_tenant.tenant.resetAdminPassword')}</FormLabel>
                  <FormControl>
                    <Input {...field} type="password" autoComplete="new-password" />
                  </FormControl>
                  <FormDescription>{t('plugin_tenant.tenant.resetAdminHint')}</FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={resetForm.control}
              name="email"
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('plugin_tenant.tenant.adminEmail')}</FormLabel>
                  <FormControl>
                    <Input {...field} type="email" autoComplete="off" />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          </FormLayout>
        </Form>
      </ResponsiveDialog>
    </PageContainer>
  )
}
