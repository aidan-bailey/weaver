import { createContext, useCallback, useContext, useId, useLayoutEffect, useState, type ReactNode } from 'react'

type ReportForm = (id: string, unsaved: boolean) => void

const UnsavedFormsContext = createContext<ReportForm | null>(null)

/** Takes the reports of the forms inside a page; its value is `reportForm` from `useUnsavedForms`. */
export const UnsavedFormsProvider = UnsavedFormsContext.Provider

/** For a page that asks before it is left: whether a form inside it holds typed text that nobody saved. */
export function useUnsavedForms(): { hasUnsavedForm: boolean; reportForm: ReportForm } {
  const [unsaved, setUnsaved] = useState<readonly string[]>([])
  const reportForm = useCallback<ReportForm>(
    (id, isUnsaved) => setUnsaved((ids) => [...ids.filter((other) => other !== id), ...(isUnsaved ? [id] : [])]),
    [],
  )
  return { hasUnsavedForm: unsaved.length > 0, reportForm }
}

/**
 * For a form: says whether it holds typed text, until it goes away. Text being saved counts too: the save can fail, and
 * clearing the text once it has succeeded ends the report. Outside such a page it does nothing.
 */
export function useUnsavedForm(unsaved: boolean) {
  const report = useContext(UnsavedFormsContext)
  const id = useId()
  // A layout effect, so that the page knows before the next event: with a passive one, a link followed right after a keystroke left without asking.
  useLayoutEffect(() => {
    if (!unsaved || !report) return
    report(id, true)
    return () => report(id, false)
  }, [unsaved, report, id])
}

/**
 * A tab's content, or one of several threads. It stays mounted but hidden behind another while a form in it holds typed
 * text (or while `keep` is set), so that a look at the other drops neither the text nor the reason it didn't save. The
 * page around it still hears of the form.
 */
export function UnsavedFormsTab({ active, keep = false, children }: { active: boolean; keep?: boolean; children: ReactNode }) {
  const { hasUnsavedForm, reportForm } = useUnsavedForms()
  useUnsavedForm(hasUnsavedForm)
  if (!active && !keep && !hasUnsavedForm) return null
  return (
    <UnsavedFormsProvider value={reportForm}>
      <div hidden={!active}>{children}</div>
    </UnsavedFormsProvider>
  )
}
