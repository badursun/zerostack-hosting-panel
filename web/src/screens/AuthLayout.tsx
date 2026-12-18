import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Logo, Wordmark } from '@/layout/Logo'
import { LanguageSwitch } from '@/screens/LanguageSwitch'
import { useI18n } from '@/i18n/provider'

export function AuthLayout({ title, description, children }: { title: string; description?: string; children: React.ReactNode }) {
  const { t } = useI18n()
  return (
    <div className="bg-muted/40 flex min-h-dvh flex-col">
      <header className="flex items-center justify-end px-4 py-3 sm:px-6">
        <LanguageSwitch />
      </header>
      <main className="flex flex-1 items-start justify-center px-4 pt-[8vh] pb-10">
        <div className="grid w-full max-w-sm gap-6">
          <div className="flex items-center justify-center gap-3">
            <Logo className="size-10" />
            <Wordmark name={t('app.name')} className="h-6" />
          </div>
          <Card>
            <CardHeader>
              <CardTitle>
                <h1 className="text-lg">{title}</h1>
              </CardTitle>
              {description && <CardDescription>{description}</CardDescription>}
            </CardHeader>
            <CardContent>{children}</CardContent>
          </Card>
        </div>
      </main>
    </div>
  )
}
