import { defineConfig, devices } from '@playwright/test';
import dotenv from 'dotenv';
import path from 'path';

// Load .env from repo root so tests can use ADMIN_EMAIL / ADMIN_PASSWORD
dotenv.config({ path: path.resolve(__dirname, '../.env'), quiet: true });

const isDocker = !!process.env.BASE_URL && !process.env.BASE_URL.includes('localhost');

export default defineConfig({
  testDir: './tests',
  outputDir: './test-results',
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 2 : isDocker ? 2 : 0,
  workers: process.env.CI ? 1 : isDocker ? 4 : undefined,
  reporter: [
    ['html', { outputFolder: './playwright-report' }],
    ['list'],
  ],
  use: {
    baseURL: process.env.BASE_URL || 'http://localhost:5173',
    screenshot: 'on',
    trace: 'on-first-retry',
    actionTimeout: isDocker ? 15000 : 10000,
  },
  projects: [
    {
      name: 'setup',
      testMatch: /auth\.setup\.ts/,
    },
    {
      // Admin tests mutate global state (SMTP, auth settings) — run them
      // first so other tests that depend on that state don't race.
      name: 'admin',
      testMatch: /tests\/admin\//,
      testIgnore: /assistant-agentic-workflow|assistant-runs|assistant-waiting|tests\/admin\/item-checks\.spec\.ts$|tests\/admin\/item-findings\.spec\.ts$/,
      use: { ...devices['Desktop Chrome'] },
      dependencies: ['setup'],
    },
    {
      // assistant.spec.ts (admin project) and the agentic workflow spec both switch
      // the global assistant_enabled setting, so the second runs after the first's
      // project: in parallel, one turns the panel off under the other.
      name: 'admin-assistant',
      testMatch: /assistant-agentic-workflow/,
      use: { ...devices['Desktop Chrome'] },
      dependencies: ['admin'],
    },
    {
      // Transition actions that run an assistant skill: the spec switches the same global
      // assistant_enabled setting, so it runs after admin-assistant, never beside it.
      name: 'admin-assistant-runs',
      testMatch: /assistant-runs/,
      use: { ...devices['Desktop Chrome'] },
      dependencies: ['admin-assistant'],
    },
    {
      // An item chat waiting on the user (ADEVT-921): the spec switches the global assistant_enabled and
      // feature_assistant_waiting settings and the model provider, so it runs after admin-assistant-runs.
      name: 'admin-assistant-waiting',
      testMatch: /assistant-waiting/,
      use: { ...devices['Desktop Chrome'] },
      dependencies: ['admin-assistant-runs'],
    },
    {
      // The Item checks card turns semantic search on, which semantic-search.spec.ts
      // (admin project) expects off, so it runs after the whole assistant chain.
      name: 'admin-item-checks',
      testMatch: /tests\/admin\/item-checks\.spec\.ts$/,
      use: { ...devices['Desktop Chrome'] },
      dependencies: ['admin-assistant-waiting'],
    },
    {
      // A finding shown on an item, dismissed and restored, and the list filter (ADEVT-629): the spec
      // switches the same global settings as item-checks.spec.ts, so it runs after that project.
      name: 'admin-item-findings',
      testMatch: /tests\/admin\/item-findings\.spec\.ts$/,
      use: { ...devices['Desktop Chrome'] },
      dependencies: ['admin-item-checks'],
    },
    {
      // After admin tests: configure SMTP (Mailpit) and enable auth providers
      // so chromium tests can use email registration without touching settings.
      name: 'chromium-setup',
      testMatch: /chromium\.setup\.ts/,
      dependencies: ['admin', 'admin-assistant', 'admin-assistant-runs', 'admin-assistant-waiting', 'admin-item-checks', 'admin-item-findings'],
    },
    {
      name: 'chromium',
      testIgnore: [/tests\/admin\//, /\.setup\.ts$/, /namespace/],
      use: { ...devices['Desktop Chrome'] },
      dependencies: ['setup', 'chromium-setup'],
    },
    {
      // Namespace tests use the global namespaces_enabled setting.
      // fullyParallel:false serialises tests *within* each file; files still
      // run in parallel which is safe because these tests only call
      // enableNamespaces (idempotent).
      name: 'namespace',
      testMatch: /namespace/,
      testIgnore: /namespace-toggle/,
      use: { ...devices['Desktop Chrome'] },
      dependencies: ['setup', 'chromium-setup'],
      fullyParallel: false,
    },
    {
      // Tests that call disableNamespaces must run AFTER all other namespace
      // tests to avoid toggling global state out from under them.
      name: 'namespace-toggle',
      testMatch: /namespace-toggle/,
      use: { ...devices['Desktop Chrome'] },
      dependencies: ['namespace'],
      fullyParallel: false,
    },
    {
      name: 'cleanup',
      testMatch: /cleanup\.teardown\.ts/,
      dependencies: ['chromium', 'namespace-toggle'],
    },
  ],
});
