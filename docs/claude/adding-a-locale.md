# Adding a locale to the web app

**Symptom:** a new language's file exists and its tests pass, but the language can't be selected, or selecting it shows English.

**Cause:** a locale is registered in four places that only partly check each other. The i18n Vitest suite compares every locale file with `web/src/i18n/en.json`, but nothing checks that the file is imported or offered to the user.

**Rule:** make all four edits in one commit.

## Procedure

1. **Translate.** Create `web/src/i18n/<code>.json` with a full translation of `en.json`: every key, every `{{var}}` placeholder and `<Trans>` tag kept, plural keys with their `_one`/`_other` suffixes (add the forms the language needs).
2. **Load it.** Import the file in `web/src/i18n/index.ts` and add it to the `resources` map.
3. **Type it.** Add the code to the `Language` type union in `web/src/contexts/LanguageContext.tsx`.
4. **Offer it.** Add an entry to the `SUPPORTED_LANGUAGES` array in the same file.
5. **Translate the server's strings too, if the locale should get translated email:** `api/internal/i18n/translations/` holds one file per language for the API, checked by `TestT_AllLanguagesLoaded` (`api/internal/i18n/i18n_test.go`).
6. **Verify:** `make test-web` runs the `i18n completeness` suite (`web/src/i18n/i18n.test.ts`): missing and extra keys, placeholders, tags, empty values, and values left identical to English.

## Traps

- **Untranslated values fail the suite.** A value copied from English is flagged; a term that is genuinely the same in both languages goes in `SAME_VALUE_ALLOWED` in `web/src/i18n/i18n.test.ts`.
- **`web/src/i18n/en.json` groups its keys with blank lines, which the other locale files do not have.** Rewriting it by loading and dumping the JSON drops every group with no error and turns a few added keys into a diff of the whole file. Add keys to the locale files line by line.
- **Error keys arrive from the API.** `errors.<key>` entries mirror the keys `model.NewKeyedError` returns; translate them all, or users see the raw English message.

## What the gates won't tell you

Steps 2 to 4: a locale file that is never imported, typed or listed passes every test.
