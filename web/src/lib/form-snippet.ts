import type { Language } from '@/i18n/i18n'

/** The short contact form snippet, kept identical to deploy/guides/contact-form.md and its Turkish copy. */
export const CONTACT_FORM_SNIPPETS: Record<Language, string> = {
  en: `<form data-zerostack-form action="/_zerostack/form" method="post" accept-charset="utf-8">
  <label>Name <input name="name" required></label>
  <label>E-mail <input name="email" type="email" required></label>
  <label>Message <textarea name="message" required></textarea></label>
  <button>Send</button>
  <p data-form-status></p>
</form>
<script src="/_zerostack/form-helper.js" defer></script>`,
  tr: `<form data-zerostack-form action="/_zerostack/form" method="post" accept-charset="utf-8">
  <label>Ad <input name="ad" required></label>
  <label>E-posta <input name="email" type="email" required></label>
  <label>Mesaj <textarea name="mesaj" required></textarea></label>
  <button>Gönder</button>
  <p data-form-status></p>
</form>
<script src="/_zerostack/form-helper.js" defer></script>`,
}

export function contactFormSnippet(lang: Language): string {
  return CONTACT_FORM_SNIPPETS[lang]
}
