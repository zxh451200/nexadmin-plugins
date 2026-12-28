import { useEffect, useState } from 'react'
import { zodResolver } from '@hookform/resolvers/zod'
import { Pencil, Plus, Trash2 } from 'lucide-react'
import i18n from 'i18next'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { z } from 'zod'
import { Can } from '@/framework/auth/Can'
import { usePermission } from '@/framework/auth/usePermission'
import { useConfirm } from '@/framework/components/ConfirmDialog'
import { pageAfterDelete } from '@/framework/hooks/page-fallback'
import { DataTable, type Column } from '@/framework/components/DataTable'
import { DictSelect } from '@/framework/components/DictSelect'
import { DictTag } from '@/framework/components/DictTag'
import { FilterBar } from '@/framework/components/FilterBar'
import { FormGrid, FormGridFull, FormLayout } from '@/framework/components/FormLayout'
import { PageContainer, PageHeader } from '@/framework/components/PageHeader'
import { ResponsiveDialog } from '@/framework/components/ResponsiveDialog'
import { RowActions, type RowActionItem } from '@/framework/components/RowActions'
import { SwitchField } from '@/framework/components/SwitchField'
import { TreeSelect } from '@/framework/components/TreeSelect'
import { hasActiveFilterValues } from '@/framework/components/table/use-client-filter'
import { Badge } from '@/framework/ui/badge'
import { Button } from '@/framework/ui/button'
import { Form, FormControl, FormDescription, FormField, FormItem, FormLabel, FormMessage } from '@/framework/ui/form'
import { Input } from '@/framework/ui/input'
import { Textarea } from '@/framework/ui/textarea'
import {
  useDeleteTenantPackages,
  useMenuOptions,
  useSaveTenantPackage,
  useTenantPackages,
  type TenantPackageRow,
} from './api'

const nonNeg = z.number().int().min(0)
const schema = z
  .object({
    name: z.string().trim().min(1).max(100),
    menuUnrestricted: z.boolean(),
    menuIds: z.array(z.string()),
    maxUsers: nonNeg,
    maxRoles: nonNeg,
    maxStorageMb: nonNeg,
    aiDailyQuota: nonNeg,
    status: z.string().min(1),
    remark: z.string().max(500).optional(),
  })
  .superRefine((v, ctx) => {
    if (!v.menuUnrestricted && v.menuIds.length === 0) {
      ctx.addIssue({ code: 'custom', path: ['menuIds'], message: i18n.t('plugin_tenant.tenantPkg.err.menuRequired') })
    }
  })
type FormValues = z.infer<typeof schema>
const empty: FormValues = {
  name: '',
  menuUnrestricted: false,
  menuIds: [],
  maxUsers: 0,
  maxRoles: 0,
  maxStorageMb: 0,
  aiDailyQuota: 0,
  status: '1',
  remark: '',
}

const numValue = (v: number) => (Number.isNaN(v) ? '' : v)
const numChange = (v: string) => (v === '' || Number.isNaN(Number(v)) ? 0 : Number(v))

function formatMb(mb: number, unlimited: string) {
  if (!mb) return unlimited
  return mb >= 1024 ? `${+(mb / 1024).toFixed(1)} GB` : `${mb} MB`
}

export default function TenantPackagePage() {
  const { t, i18n } = useTranslation()
  const { has } = usePermission()
  const confirm = useConfirm()
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(10)
  // 状态是多选数组，搜索时 join 成 CSV（后端 status IN）
  const [draft, setDraft] = useState<{ keyword: string; status: string[] }>({ keyword: '', status: [] })
  const [filters, setFilters] = useState<{ keyword?: string; status?: string }>({})
  const [selected, setSelected] = useState<string[]>([])
  const [editing, setEditing] = useState<TenantPackageRow | null>(null)
  const [open, setOpen] = useState(false)

  const { data, isLoading, isError, isFetching, refetch } = useTenantPackages({
    page,
    pageSize,
    keyword: filters.keyword || undefined,
    status: filters.status,
  })
  const menus = useMenuOptions()
  const save = useSaveTenantPackage()
  const del = useDeleteTenantPackages()

  const form = useForm<FormValues>({ resolver: zodResolver(schema), defaultValues: empty })
  useEffect(() => {
    if (!open) return
    form.reset(
      editing
        ? {
            name: editing.name,
            menuUnrestricted: editing.menuUnrestricted ?? false,
            menuIds: editing.menuIds ?? [],
            maxUsers: editing.maxUsers,
            maxRoles: editing.maxRoles ?? 0,
            maxStorageMb: editing.maxStorageMb,
            aiDailyQuota: editing.aiDailyQuota ?? 0,
            status: editing.status,
            remark: editing.remark ?? '',
          }
        : empty,
    )
  }, [open, editing, form])

  const fail = (e: unknown) => toast.error(e instanceof Error ? e.message : t('common.operateFailed'))
  const openForm = (row: TenantPackageRow | null) => {
    setEditing(row)
    setOpen(true)
  }

  const submit = form.handleSubmit(async (values) => {
    try {
      await save.mutateAsync({ id: editing?.id, body: values })
      toast.success(t('common.operateSuccess'))
      setOpen(false)
    } catch (e) {
      fail(e)
    }
  })

  const remove = async (ids: string[]) => {
    if (!(await confirm({ destructive: true, description: t('plugin_tenant.tenantPkg.deleteConfirm', { count: ids.length }) }))) return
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

  const menuUnrestricted = form.watch('menuUnrestricted')
  const unlimited = t('plugin_tenant.tenantPkg.unlimited')
  const menuLabel = (r: TenantPackageRow) =>
    r.menuUnrestricted ? (
      <Badge variant="secondary">{t('plugin_tenant.tenantPkg.menuUnrestrictedLabel')}</Badge>
    ) : (
      t('plugin_tenant.tenantPkg.menuCount', { count: r.menuIds?.length ?? 0 })
    )
  const columns: Column<TenantPackageRow>[] = [
    { key: 'name', title: t('plugin_tenant.tenantPkg.name'), mobile: 'title' },
    {
      key: 'status',
      title: t('common.status'),
      mobile: 'sub',
      render: (r) => <DictTag dict="sys_status" value={r.status} />,
    },
    {
      key: 'menuIds',
      title: t('plugin_tenant.tenantPkg.menus'),
      mobile: 'sub',
      render: (r) => (
        <>
          <span className="hidden md:inline">{menuLabel(r)}</span>
          <span className="block max-w-[16rem] truncate md:hidden">
            {r.menuUnrestricted
              ? t('plugin_tenant.tenantPkg.menuUnrestrictedLabel')
              : t('plugin_tenant.tenantPkg.menuCount', { count: r.menuIds?.length ?? 0 })}
            {' · '}
            {[
              `${t('plugin_tenant.tenantPkg.maxUsers')} ${r.maxUsers || unlimited}`,
              `${t('plugin_tenant.tenantPkg.maxStorage')} ${formatMb(r.maxStorageMb, unlimited)}`,
            ].join(' · ')}
          </span>
        </>
      ),
    },
    {
      key: 'maxUsers',
      title: t('plugin_tenant.tenantPkg.maxUsers'),
      align: 'end',
      mobile: 'hidden',
      render: (r) => <span className="num">{r.maxUsers || unlimited}</span>,
    },
    {
      key: 'maxRoles',
      title: t('plugin_tenant.tenantPkg.maxRoles'),
      align: 'end',
      mobile: 'hidden',
      render: (r) => <span className="num">{r.maxRoles || unlimited}</span>,
    },
    {
      key: 'maxStorageMb',
      title: t('plugin_tenant.tenantPkg.maxStorage'),
      align: 'end',
      mobile: 'hidden',
      render: (r) => <span className="num">{formatMb(r.maxStorageMb, unlimited)}</span>,
    },
    {
      key: 'aiDailyQuota',
      title: t('plugin_tenant.tenantPkg.aiDailyQuota'),
      align: 'end',
      mobile: 'hidden',
      render: (r) => <span className="num">{r.aiDailyQuota || unlimited}</span>,
    },
    { key: 'remark', title: t('common.remark'), mobile: 'hidden' },
    {
      key: 'createdAt',
      title: t('common.createdAt'),
      mobile: 'hidden',
      render: (r) => <span className="num">{new Date(r.createdAt).toLocaleDateString(i18n.language)}</span>,
    },
  ]

  return (
    <PageContainer>
      <PageHeader title={t('plugin_tenant.tenantPkg.title')} description={t('plugin_tenant.tenantPkg.description')} />

      <FilterBar
        onSearch={() => {
          setPage(1)
          setFilters({ keyword: draft.keyword || undefined, status: draft.status.length ? draft.status.join(',') : undefined })
        }}
        onReset={() => {
          setDraft({ keyword: '', status: [] })
          setFilters({})
          setPage(1)
        }}
      >
        <Input
          className="md:w-64"
          value={draft.keyword}
          onChange={(e) => setDraft((d) => ({ ...d, keyword: e.target.value }))}
          placeholder={t('plugin_tenant.tenantPkg.searchPlaceholder')}
          aria-label={t('common.keyword')}
        />
        <DictSelect
          className="md:w-44"
          dict="sys_status"
          multiple
          value={draft.status}
          onChange={(v) => setDraft((d) => ({ ...d, status: v }))}
          placeholder={t('common.status')}
        />
      </FilterBar>

      <DataTable<TenantPackageRow>
        toolbar={
          <Can perm="tenant:pkgCreate">
            <Button type="button" onClick={() => openForm(null)}>
              <Plus aria-hidden="true" />
              {t('common.add')}
            </Button>
          </Can>
        }
        columns={columns}
        data={data?.list ?? []}
        mobileDense
        rowKey="id"
        loading={isLoading}
        isError={isError}
        onRetry={() => refetch()}
        retrying={isFetching}
        hasFilters={hasActiveFilterValues(filters)}
        columnSettingsKey="tenantPkg"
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
          <Can perm="tenant:pkgDelete">
            <Button type="button" variant="destructive" size="sm" onClick={() => remove(ids)}>
              <Trash2 className="me-1 h-4 w-4" aria-hidden="true" />
              {t('common.delete')}
            </Button>
          </Can>
        )}
        rowActions={(row) => {
          const actions: RowActionItem[] = []
          if (has('tenant:pkgUpdate')) actions.push({ key: 'edit', label: t('common.edit'), icon: <Pencil className="size-4" aria-hidden="true" />, onSelect: () => openForm(row) })
          if (has('tenant:pkgDelete')) actions.push({ key: 'delete', label: t('common.delete'), icon: <Trash2 className="size-4" aria-hidden="true" />, onSelect: () => void remove([row.id]), destructive: true })
          return <RowActions actions={actions} primaryKey="edit" />
        }}
      />

      <ResponsiveDialog
        open={open}
        onOpenChange={setOpen}
        size="lg"
        side="right"
        title={editing ? t('plugin_tenant.tenantPkg.edit') : t('plugin_tenant.tenantPkg.create')}
        footer={
          <>
            <Button type="button" variant="outline" onClick={() => setOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button type="submit" form="tenant-pkg-form" disabled={save.isPending}>
              {t('common.save')}
            </Button>
          </>
        }
      >
        <Form {...form}>
          <FormLayout id="tenant-pkg-form" onSubmit={submit}>
            <FormGrid>
              <FormField
                control={form.control}
                name="name"
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('plugin_tenant.tenantPkg.name')}</FormLabel>
                    <FormControl>
                      <Input {...field} />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
              <FormField
                control={form.control}
                name="status"
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('common.status')}</FormLabel>
                    <FormControl>
                      <DictSelect dict="sys_status" value={field.value} onChange={field.onChange} allowClear={false} />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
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
                        value={numValue(field.value)}
                        onChange={(e) => field.onChange(numChange(e.target.value))}
                      />
                    </FormControl>
                    <FormDescription>{t('plugin_tenant.tenantPkg.zeroUnlimited')}</FormDescription>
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
                        value={numValue(field.value)}
                        onChange={(e) => field.onChange(numChange(e.target.value))}
                      />
                    </FormControl>
                    <FormDescription>{t('plugin_tenant.tenantPkg.zeroUnlimited')}</FormDescription>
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
                        value={numValue(field.value)}
                        onChange={(e) => field.onChange(numChange(e.target.value))}
                      />
                    </FormControl>
                    <FormDescription>{t('plugin_tenant.tenantPkg.zeroUnlimited')}</FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
              <FormField
                control={form.control}
                name="aiDailyQuota"
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('plugin_tenant.tenantPkg.aiDailyQuota')}</FormLabel>
                    <FormControl>
                      <Input
                        type="number"
                        inputMode="numeric"
                        min={0}
                        value={numValue(field.value)}
                        onChange={(e) => field.onChange(numChange(e.target.value))}
                      />
                    </FormControl>
                    <FormDescription>{t('plugin_tenant.tenantPkg.zeroUnlimited')}</FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
              <FormGridFull>
                <div className="flex flex-col gap-3">
                  <SwitchField
                    control={form.control}
                    name="menuUnrestricted"
                    label={t('plugin_tenant.tenantPkg.menuUnrestricted')}
                    description={t('plugin_tenant.tenantPkg.menuUnrestrictedHint')}
                  />
                  <FormField
                    control={form.control}
                    name="menuIds"
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('plugin_tenant.tenantPkg.menus')}</FormLabel>
                        <FormControl>
                          <TreeSelect
                            multiple
                            disabled={menuUnrestricted}
                            data={menus.data ?? []}
                            labelKey="label"
                            value={field.value}
                            onChange={field.onChange}
                            placeholder={t('common.pleaseSelect')}
                          />
                        </FormControl>
                        {menuUnrestricted ? <FormDescription>{t('plugin_tenant.tenantPkg.menuUnrestrictedActive')}</FormDescription> : null}
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                </div>
              </FormGridFull>
              <FormGridFull>
                <FormField
                  control={form.control}
                  name="remark"
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('common.remark')}</FormLabel>
                      <FormControl>
                        <Textarea rows={3} {...field} value={field.value ?? ''} />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </FormGridFull>
            </FormGrid>
          </FormLayout>
        </Form>
      </ResponsiveDialog>
    </PageContainer>
  )
}
