/**
 * The messages of a language with more plural forms than the `_one` and `_other` the locale files hold. A count whose
 * form has no message falls back to English, not to `_other`: Arabic showed "5 other members". Every form the language
 * uses and the file lacks takes the `_other` text; a file that gives a form keeps its own.
 */
export function withPluralForms(language: string, messages: Record<string, string>): Record<string, string> {
  const forms = new Intl.PluralRules(language).resolvedOptions().pluralCategories
  const filled = { ...messages }
  for (const [key, text] of Object.entries(messages)) {
    if (!key.endsWith('_other')) continue
    const base = key.slice(0, -'other'.length)
    for (const form of forms) filled[base + form] ??= text
  }
  return filled
}
