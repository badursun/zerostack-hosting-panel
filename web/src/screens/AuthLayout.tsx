import picture from '@/assets/login.webp'
import { Logo, Wordmark } from '@/layout/Logo'
import { LanguageSwitch } from '@/screens/LanguageSwitch'
import { useI18n } from '@/i18n/provider'

/** The way in: the picture with the logo beside the form (9 to 3), on a phone above it (20 to 80).
 * Both fill the window exactly; a form that is too tall scrolls in its own part. */
export function AuthLayout({ title, description, children }: { title: string; description?: string; children: React.ReactNode }) {
  const { t } = useI18n()
  return (
    <div className="grid h-svh grid-cols-[minmax(0,1fr)] grid-rows-[20%_80%] md:grid-cols-[minmax(0,9fr)_minmax(22rem,3fr)] md:grid-rows-[100%]">
      <header className="relative flex items-center justify-center overflow-hidden bg-[#111] text-white md:items-start md:justify-start md:p-10">
        <img src={picture} alt="" className="absolute inset-0 size-full object-cover object-left-top md:object-[left_center]" />
        {/* On a phone the logo lies over the blocks, which have its colour. */}
        <div aria-hidden="true" className="absolute inset-0 bg-black/60 md:hidden" />
        <div className="relative flex items-center gap-3">
          <Logo className="size-10" />
          <Wordmark name={t('app.name')} className="h-6" />
        </div>
      </header>
      <div className="bg-card flex flex-col overflow-y-auto overscroll-contain px-6 py-5 md:px-8 md:py-8">
        <main className="mx-auto my-auto grid w-full max-w-sm gap-6 py-4">
          <div className="grid gap-1.5">
            <h1 className="text-xl font-semibold">{title}</h1>
            {description && <p className="text-muted-foreground text-sm">{description}</p>}
          </div>
          {children}
        </main>
        <footer className="flex justify-center">
          <LanguageSwitch />
        </footer>
      </div>
    </div>
  )
}
