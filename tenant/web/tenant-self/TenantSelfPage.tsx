import { useEffect, useMemo, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { Building2, HardDrive, RotateCcw, Save, ShieldCheck, Users } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { ChartCard } from '@/framework/components/ChartCard'
import { EmptyState } from '@/framework/components/EmptyState'
import { ImageUrlField } from '@/framework/components/ImageUrlField'
import { PageContainer, PageHeader } from '@/framework/components/PageHeader'
import { StatCard } from '@/framework/components/StatCard'
import { TrendChart } from '@/framework/components/TrendChart'
import { ApiError } from '@/framework/request/http'
import { Badge } from '@/framework/ui/badge'
import { Button } from '@/framework/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/framework/ui/card'
import { Input } from '@/framework/ui/input'
import { Label } from '@/framework/ui/label'
import { Skeleton } from '@/framework/ui/skeleton'
import { useSaveTenantSelf, useTenantSelf, type TenantSelf, type TenantSelfInput } from './api'

const EMPTY: TenantSelfInput = { companyName: '', contactName: '', contactPhone: '', contactEmail: '', logoUrl: '' }
const EMAIL_RE = /^[^@\s]+@[^@\s]+$/

/** 与后端 validLogoURL 对齐：站内绝对路径或带 host 的 http(s) 绝对地址 */
function isValidLogoUrl(raw: string): boolean {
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

/** 与服务端 StateAt 对齐：active 但已过到期日时按过期展示 */
const effectiveStatus = (d: TenantSelf) => (d.status === 'active' && d.daysLeft < 0 ? 'expired' : d.status)

const toForm = (d: TenantSelf): TenantSelfInput => ({
  companyName: d.companyName,
  contactName: d.contactName,
  contactPhone: d.contactPhone,
  contactEmail: d.contactEmail,
  logoUrl: d.logoUrl,
})

const formatMb = (mb: number) => (mb >= 1024 ? `${+(mb / 1024).toFixed(1)} GB` : `${mb} MB`)
const percent = (used: number, max: number) => (max > 0 ? Math.min(100, Math.round((used / max) * 100)) : 0)
const tone = (p: number) => (p >= 100 ? 'destructive' : p >= 80 ? 'warning' : 'primary')

function InfoRow({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5 py-2">
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className="truncate text-sm font-medium text-foreground">{children}</dd>
    </div>
  )
}

function Field({
  id,
  label,
  value,
  onChange,
  error,
  type = 'text',
  autoComplete,
}: {
  id: string
  label: string
  value: string
  onChange: (v: string) => void
  error?: string
  type?: string
  autoComplete?: string
}) {
  return (
    <div className="space-y-1.5">
      <Label htmlFor={id}>{label}</Label>
      <Input id={id} type={type} value={value} autoComplete={autoComplete} onChange={(e) => onChange(e.target.value)} aria-invalid={!!error} />
      {error ? <p className="text-xs text-destructive">{error}</p> : null}
    </div>
  )
}

export default function TenantSelfPage() {
  const { t, i18n } = useTranslation()
  const { data, isLoading, isError, error, refetch, isFetching } = useTenantSelf()
  const save = useSaveTenantSelf()
  const [form, setForm] = useState<TenantSelfInput>(EMPTY)
  const [errors, setErrors] = useState<Partial<Record<keyof TenantSelfInput, string>>>({})

  useEffect(() => {
    if (data) setForm(toForm(data))
  }, [data])

  const trend = useMemo(
    () => (data?.trend ?? []).map((p) => ({ day: p.day.slice(5), users: p.users, roles: p.roles, storageMB: p.storageMB })),
    [data?.trend],
  )

  const status = data ? effectiveStatus(data) : null
  const header = (
    <PageHeader
      title={t('plugin_tenant.tenantSelf.title')}
      description={t('plugin_tenant.tenantSelf.description')}
      actions={
        data && !isError ? (
          <div className="flex items-center gap-2">
            <Badge variant={status === 'active' ? 'success' : status === 'expired' ? 'destructive' : 'warning'}>
              {t(`plugin_tenant.tenantSelf.status.${status}`)}
            </Badge>
            <span className="text-xs text-muted-foreground">
              {new Date(data.expireAt).toLocaleDateString(i18n.language)} ·{' '}
              {data.daysLeft >= 0 ? t('plugin_tenant.tenantSelf.daysLeft', { count: data.daysLeft }) : t('plugin_tenant.tenantSelf.expiredDays', { count: -data.daysLeft })}
            </span>
          </div>
        ) : null
      }
    />
  )

  if (isLoading) {
    return (
      <PageContainer>
        {header}
        <div className="grid gap-3 md:grid-cols-3">
          {[0, 1, 2].map((i) => (
            <Skeleton key={i} className="h-28 rounded-lg" />
          ))}
        </div>
        <Skeleton className="h-72 rounded-lg" />
      </PageContainer>
    )
  }

  if (isError || !data) {
    const unmanaged = error instanceof ApiError && error.status === 404
    return (
      <PageContainer>
        {header}
        <Card>
          <CardContent>
            <EmptyState
              icon={unmanaged ? <Building2 className="size-6" aria-hidden="true" /> : <HardDrive className="size-6" aria-hidden="true" />}
              title={unmanaged ? t('plugin_tenant.tenantSelf.unmanaged') : t('common.loadFailed')}
              description={unmanaged ? t('plugin_tenant.tenantSelf.unmanagedDesc') : undefined}
              action={
                unmanaged ? undefined : (
                  <Button variant="outline" disabled={isFetching} onClick={() => void refetch()}>
                    <RotateCcw className="size-4" aria-hidden="true" />
                    {t('common.retry')}
                  </Button>
                )
              }
            />
          </CardContent>
        </Card>
      </PageContainer>
    )
  }

  const u = data.usage
  const usersPct = percent(u.users, u.maxUsers)
  const storagePct = percent(u.storageMB, u.maxStorageMB)
  const rolesPct = percent(u.roles, u.maxRoles)

  const submit = (e: FormEvent) => {
    e.preventDefault()
    const next: typeof errors = {}
    if (form.contactEmail && !EMAIL_RE.test(form.contactEmail.trim())) next.contactEmail = t('plugin_tenant.tenantSelf.errors.email')
    if (!isValidLogoUrl(form.logoUrl)) {
      next.logoUrl = t('plugin_tenant.tenantSelf.errors.logo')
    }
    setErrors(next)
    if (Object.keys(next).length > 0) return
    save.mutate(
      { ...form, contactEmail: form.contactEmail.trim(), logoUrl: form.logoUrl.trim() },
      {
        onSuccess: () => toast.success(t('plugin_tenant.tenantSelf.profile.saved')),
        onError: (e) => toast.error(e instanceof Error ? e.message : t('plugin_tenant.tenantSelf.profile.saveFailed')),
      },
    )
  }

  const set = (k: keyof TenantSelfInput) => (v: string) => setForm((f) => ({ ...f, [k]: v }))

  return (
    <PageContainer>
      {header}

      <div className="grid gap-3 md:grid-cols-3">
        <StatCard
          title={t('plugin_tenant.tenantSelf.usage.users')}
          value={u.users}
          hint={u.maxUsers > 0 ? `/ ${u.maxUsers}` : t('plugin_tenant.tenantSelf.unlimited')}
          progress={u.maxUsers > 0 ? usersPct : undefined}
          tone={tone(usersPct)}
          icon={<Users aria-hidden="true" />}
        />
        <StatCard
          title={t('plugin_tenant.tenantSelf.usage.storage')}
          value={formatMb(u.storageMB)}
          hint={u.maxStorageMB > 0 ? `/ ${formatMb(u.maxStorageMB)}` : t('plugin_tenant.tenantSelf.unlimited')}
          progress={u.maxStorageMB > 0 ? storagePct : undefined}
          tone={tone(storagePct)}
          icon={<HardDrive aria-hidden="true" />}
        />
        <StatCard
          title={t('plugin_tenant.tenantSelf.usage.roles')}
          value={u.roles}
          hint={u.maxRoles > 0 ? `/ ${u.maxRoles}` : t('plugin_tenant.tenantSelf.unlimited')}
          progress={u.maxRoles > 0 ? rolesPct : undefined}
          tone={tone(rolesPct)}
          icon={<ShieldCheck aria-hidden="true" />}
        />
      </div>

      <div className="grid gap-3 lg:grid-cols-5">
        <Card className="lg:col-span-2">
          <CardHeader>
            <CardTitle className="text-base font-medium">{t('plugin_tenant.tenantSelf.info.title')}</CardTitle>
          </CardHeader>
          <CardContent>
            <dl className="grid grid-cols-1 gap-x-6 divide-y divide-border sm:grid-cols-2 sm:divide-y-0">
              <InfoRow label={t('plugin_tenant.tenantSelf.info.name')}>{data.name}</InfoRow>
              <InfoRow label={t('plugin_tenant.tenantSelf.info.domain')}>{data.domain}</InfoRow>
              <InfoRow label={t('plugin_tenant.tenantSelf.info.pkg')}>{data.packageName || '—'}</InfoRow>
              <InfoRow label={t('plugin_tenant.tenantSelf.info.expire')}>{new Date(data.expireAt).toLocaleDateString(i18n.language)}</InfoRow>
              <InfoRow label={t('plugin_tenant.tenantSelf.info.ai')}>
                {data.aiEnabled
                  ? t('plugin_tenant.tenantSelf.aiUsedToday', {
                      used: data.aiUsedToday ?? u.aiUsedToday ?? 0,
                      quota: data.aiDailyQuota > 0 ? t('plugin_tenant.tenantSelf.aiPerDay', { count: data.aiDailyQuota }) : t('plugin_tenant.tenantSelf.unlimited'),
                    })
                  : t('plugin_tenant.tenantSelf.disabled')}
              </InfoRow>
              <InfoRow label={t('plugin_tenant.tenantSelf.info.status')}>{t(`plugin_tenant.tenantSelf.status.${status}`)}</InfoRow>
            </dl>
          </CardContent>
        </Card>

        <ChartCard className="lg:col-span-3" title={t('plugin_tenant.tenantSelf.trend.title')}>
          {trend.length < 2 ? (
            <EmptyState title={t('plugin_tenant.tenantSelf.trend.empty')} description={t('plugin_tenant.tenantSelf.trend.emptyDesc')} />
          ) : (
            <TrendChart
              data={trend}
              xKey="day"
              type="area"
              height={230}
              series={[
                { key: 'users', label: t('plugin_tenant.tenantSelf.usage.users') },
                { key: 'roles', label: t('plugin_tenant.tenantSelf.usage.roles') },
                { key: 'storageMB', label: t('plugin_tenant.tenantSelf.usage.storage') },
              ]}
            />
          )}
        </ChartCard>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="text-base font-medium">{t('plugin_tenant.tenantSelf.profile.title')}</CardTitle>
          <p className="text-xs text-muted-foreground">{t('plugin_tenant.tenantSelf.profile.desc')}</p>
        </CardHeader>
        <CardContent>
          <form onSubmit={submit} noValidate className="space-y-5">
            <div className="grid gap-4 md:grid-cols-3">
              <Field id="tenant-company" label={t('plugin_tenant.tenantSelf.profile.companyName')} value={form.companyName} onChange={set('companyName')} />
              <Field id="tenant-contact" label={t('plugin_tenant.tenantSelf.profile.contactName')} value={form.contactName} onChange={set('contactName')} autoComplete="name" />
              <Field id="tenant-phone" label={t('plugin_tenant.tenantSelf.profile.contactPhone')} value={form.contactPhone} onChange={set('contactPhone')} type="tel" autoComplete="tel" />
              <Field
                id="tenant-email"
                label={t('plugin_tenant.tenantSelf.profile.contactEmail')}
                value={form.contactEmail}
                onChange={set('contactEmail')}
                error={errors.contactEmail}
                type="email"
                autoComplete="email"
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="tenant-logo">{t('plugin_tenant.tenantSelf.profile.logo')}</Label>
              <ImageUrlField
                value={form.logoUrl}
                onChange={set('logoUrl')}
                title={t('plugin_tenant.tenantSelf.profile.logo')}
                hint={t('plugin_tenant.tenantSelf.profile.logoHint')}
                placeholder="/uploads/logo.png"
                previewBelow
                aria-label={t('plugin_tenant.tenantSelf.profile.logo')}
              />
              {errors.logoUrl ? <p className="text-xs text-destructive">{errors.logoUrl}</p> : null}
            </div>
            <div className="flex flex-wrap justify-end gap-2 border-t border-border pt-4">
              <Button type="button" variant="ghost" disabled={save.isPending} onClick={() => { setForm(toForm(data)); setErrors({}) }}>
                <RotateCcw aria-hidden="true" />
                {t('plugin_tenant.tenantSelf.profile.reset')}
              </Button>
              <Button type="submit" disabled={save.isPending}>
                <Save aria-hidden="true" />
                {t('plugin_tenant.tenantSelf.profile.save')}
              </Button>
            </div>
          </form>
        </CardContent>
      </Card>
    </PageContainer>
  )
}
