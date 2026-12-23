import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Mail, ShieldCheck } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { StackableSheet } from '@/components/sheets'
import { formsApi } from '@/api/hooks'
import type { FormsPlan, FoundForm, Site } from '@/api/types'
import { errorMessage } from '@/i18n/errors'
import type { Translate } from '@/i18n/i18n'
import { useI18n } from '@/i18n/provider'
import { ChoiceList } from '@/ui/choice-list'
import { ErrorAlert } from '@/ui/form'
import { GuideLink } from '@/ui/guide-link'
import { Notice } from '@/ui/notice'
import { useToast } from '@/ui/toast'
import { ToolRunning } from '@/ui/tool'

type Ids = ReadonlySet<string>

const idOf = (form: FoundForm) => `${form.path}#${form.index}`

function stateText(t: Translate, form: FoundForm): string {
  return t(`forms.connect.state.${form.state}`, { target: form.target })
}

/** Forms in the pages of a site that lead nowhere, to choose from: each shows its tag now and then.
 * Only those that look like broken contact forms are chosen at first. */
export function ConnectFormsSheet({ site, open, onClose }: { site: Site; open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const toast = useToast()
  // What was left out by hand; until then, everything that was not suggested.
  const [chosenOut, setChosenOut] = useState<{ generation: number; ids: Ids } | null>(null)
  const query = useQuery({ queryKey: ['forms-plan', site.id], queryFn: () => formsApi.plan(site.id), enabled: open, staleTime: 0, gcTime: 0, refetchOnWindowFocus: false })
  const plan = query.isFetching ? undefined : query.data
  const left: Ids =
    plan && chosenOut?.generation === plan.generation ? chosenOut.ids : new Set((plan?.forms ?? []).filter((f) => !f.suggested).map(idOf))
  const chosen = (plan?.forms ?? []).filter((f) => f.after && !left.has(idOf(f)))
  const connect = useMutation({
    mutationFn: (p: FormsPlan) => formsApi.connect(site.id, p.generation, chosen.map(({ path, index }) => ({ path, index }))),
    onSuccess: ({ connected }) => {
      toast(t('forms.connect.done', { count: connected }))
      void qc.invalidateQueries()
      onClose()
    },
    onError: (err) => {
      toast(errorMessage(t, err), 'error')
      void query.refetch()
    },
  })

  return (
    <StackableSheet
      open={open}
      onOpenChange={(o) => !o && onClose()}
      title={t('forms.connect.title')}
      size="lg"
      busy={connect.isPending}
      footer={
        <Button type="button" disabled={!plan || chosen.length === 0 || connect.isPending} onClick={() => plan && connect.mutate(plan)}>
          {chosen.length > 0 ? t('forms.connect.start', { count: chosen.length }) : t('forms.connect.startNone')}
        </Button>
      }
    >
      <div className="grid grid-cols-[minmax(0,1fr)] gap-5">
        {query.isFetching && <ToolRunning title={t('forms.connect.planning')} hint={t('forms.connect.planningHint')} />}
        {query.isError && !query.isFetching && (
          <div className="grid gap-3">
            <ErrorAlert message={errorMessage(t, query.error)} />
            <Button type="button" variant="outline" size="sm" className="w-fit" onClick={() => void query.refetch()}>
              {t('common.retry')}
            </Button>
          </div>
        )}
        {plan && plan.forms.length === 0 && <Notice>{t('forms.connect.none')}</Notice>}
        {plan && plan.forms.length > 0 && (
          <>
            <div className="grid gap-2">
              <p className="text-muted-foreground flex items-start gap-2 text-sm">
                <ShieldCheck aria-hidden="true" className="mt-0.5 size-5 shrink-0" />
                {t('forms.connect.hint')}
              </p>
              <GuideLink guide="contact-form" className="ms-7" />
            </div>
            <ChoiceList
              title={t('forms.connect.forms')}
              left={left}
              onChange={(ids) => setChosenOut({ generation: plan.generation, ids })}
              items={plan.forms.map((form) => ({
                id: idOf(form),
                title: t('forms.connect.where', { path: form.path, line: form.line }),
                icon: <Mail aria-hidden="true" className="text-muted-foreground size-5 shrink-0" />,
                aside: stateText(t, form),
                blocked: form.reason ? t(`forms.connect.reason.${form.reason}`) : form.after ? undefined : stateText(t, form),
                settled: !form.reason && !form.after && form.state === 'connected',
                details: [
                  ...(form.fields.length > 0 ? [t('forms.connect.fields', { fields: form.fields.join(', ') })] : []),
                  t('forms.connect.now', { tag: form.before }),
                  ...(form.after ? [t('forms.connect.then', { tag: form.after })] : []),
                ],
              }))}
            />
          </>
        )}
      </div>
    </StackableSheet>
  )
}
