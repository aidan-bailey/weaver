import js from '@eslint/js'
import globals from 'globals'
import reactHooks from 'eslint-plugin-react-hooks'
import reactRefresh from 'eslint-plugin-react-refresh'
import tseslint from 'typescript-eslint'
import { defineConfig, globalIgnores } from 'eslint/config'

export default defineConfig([
  globalIgnores(['dist']),
  {
    files: ['**/*.{ts,tsx}'],
    extends: [
      js.configs.recommended,
      tseslint.configs.recommended,
      reactHooks.configs.flat.recommended,
      reactRefresh.configs.vite,
    ],
    languageOptions: {
      ecmaVersion: 2020,
      globals: globals.browser,
    },
    rules: {
      // These come from the React Compiler, which react-hooks 7 bundles into
      // `recommended`. They flag code the compiler can't optimise, not bugs
      // under plain React, and Weaver doesn't run the compiler (no
      // babel-plugin-react-compiler in vite.config.ts). Turn them back on
      // together with the compiler.
      'react-hooks/refs': 'off',
      'react-hooks/set-state-in-effect': 'off',
      'react-hooks/preserve-manual-memoization': 'off',
    },
  },
  {
    // Each context file exports its Provider beside its useX() hook. Splitting
    // them only buys Fast Refresh for providers, at the cost of every
    // importer's path.
    files: ['src/contexts/**/*.tsx'],
    rules: {
      'react-refresh/only-export-components': 'off',
    },
  },
  {
    // `buttonClass` styles a link as a button and must stay beside `Button`'s variants and
    // sizes, which both read; a pure function, so Fast Refresh loses nothing worth a second file.
    files: ['src/components/ui/Button.tsx'],
    rules: {
      'react-refresh/only-export-components': ['error', { allowExportNames: ['buttonClass'] }],
    },
  },
])
