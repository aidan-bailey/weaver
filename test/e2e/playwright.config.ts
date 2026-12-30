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
      testIgnore: /tests\/admin\/(assistant-agentic-workflow|assistant-runs|assistant-waiting|item-checks|item-findings|assistant-agents|assistant-agents-dock|assistant-agent-runs|assistant-screens|session-agents|agent-users|assistant-steer)\.spec\.ts$/,
      use: { ...devices['Desktop Chrome'] },
      dependencies: ['setup'],
    },
    {
      // assistant.spec.ts (admin project) and the agentic workflow spec both switch
      // the global assistant_enabled setting, so the second runs after the first's
      // project: in parallel, one turns the panel off under the other.
      name: 'admin-assistant',
      testMatch: /tests\/admin\/assistant-agentic-workflow\.spec\.ts$/,
      use: { ...devices['Desktop Chrome'] },
      dependencies: ['admin'],
    },
    {
      // Transition actions that run an assistant skill: the spec switches the same global
      // assistant_enabled setting, so it runs after admin-assistant, never beside it.
      name: 'admin-assistant-runs',
      testMatch: /tests\/admin\/assistant-runs\.spec\.ts$/,
      use: { ...devices['Desktop Chrome'] },
      dependencies: ['admin-assistant'],
    },
    {
      // An item chat waiting on the user (ADEVT-921): the spec switches the global assistant_enabled and
      // feature_assistant_waiting settings and the model provider, so it runs after admin-assistant-runs.
      name: 'admin-assistant-waiting',
      testMatch: /tests\/admin\/assistant-waiting\.spec\.ts$/,
      use: { ...devices['Desktop Chrome'] },
      dependencies: ['admin-assistant-runs'],
    },
    {
      // An agent is global, so while a test holds a second one every admin's dock changes: a + appears and the
      // tab row shows for an Assistant-only admin, which assistant.spec.ts's loom-off check (admin project)
      // counts at zero. The spec's tests make and delete their own agent, so they run one after another, and
      // after the chain that switches assistant_enabled, the model provider and the item-check settings.
      name: 'admin-assistant-agents-dock',
      testMatch: /tests\/admin\/assistant-agents-dock\.spec\.ts$/,
      fullyParallel: false,
      use: { ...devices['Desktop Chrome'] },
      dependencies: ['admin-item-findings'],
    },
    {
      // A transition action that runs a second agent (ADEVT-919): an agent is global, so a spec that makes one runs
      // alone, after the dock spec that counts agents and before admin-assistant-agents; its tests make the agent in
      // beforeAll and run one after another.
      name: 'admin-assistant-agent-runs',
      testMatch: /tests\/admin\/assistant-agent-runs\.spec\.ts$/,
      fullyParallel: false,
      use: { ...devices['Desktop Chrome'] },
      dependencies: ['admin-assistant-agents-dock'],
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
      // Admin › Agents (ADEVT-917): agents are global and the spec edits the built-in Assistant's
      // instructions, which every assistant spec's chats run with, so it runs alone, after the whole
      // assistant chain: after admin-assistant-agents-dock, whose docks would list its agents, and
      // admin-assistant-agent-runs, which makes an agent of its own.
      name: 'admin-assistant-agents',
      testMatch: /tests\/admin\/assistant-agents\.spec\.ts$/,
      fullyParallel: false,
      use: { ...devices['Desktop Chrome'] },
      dependencies: ['admin-assistant-agent-runs'],
    },
    {
      // The screens an assistant agent shows beside its chat (ADEVT-875): an agent is global and the spec makes
      // one in beforeAll, so it runs alone, after the whole assistant chain.
      name: 'admin-assistant-screens',
      testMatch: /tests\/admin\/assistant-screens\.spec\.ts$/,
      fullyParallel: false,
      use: { ...devices['Desktop Chrome'] },
      dependencies: ['admin-assistant-agents'],
    },
    {
      // Session agents (ADEVT-950): an admin makes an agent a loom session runs as, a session starts as it by hand and
      // by a transition action, and shows its name. An agent is global (the Start dialog's "Run as" and every dock's
      // tab read it), so the spec runs alone, after the whole agent chain, makes its agent in its first test and
      // deletes it in afterAll.
      name: 'admin-session-agents',
      testMatch: /tests\/admin\/session-agents\.spec\.ts$/,
      fullyParallel: false,
      use: { ...devices['Desktop Chrome'] },
      dependencies: ['admin-assistant-screens'],
    },
    {
      // Agent users (ADEVT-1608): a session agent's user in a project, the Users list and the project's switches. The
      // spec makes session agents, which are global, so it runs alone, after session-agents.spec.ts; its tests run one
      // after another and each deletes the agent it made.
      name: 'admin-agent-users',
      testMatch: /tests\/admin\/agent-users\.spec\.ts$/,
      fullyParallel: false,
      use: { ...devices['Desktop Chrome'] },
      dependencies: ['admin-session-agents'],
    },
    {
      // Sending while the assistant replies, Stop and what it is doing (ADEVT-614): the spec switches the global
      // assistant_enabled setting, holds the assistant stub's turns and makes the stub an older runner, which every
      // chat of the instance would meet, so it runs alone, last of the chain, its tests one after another.
      name: 'admin-assistant-steer',
      testMatch: /tests\/admin\/assistant-steer\.spec\.ts$/,
      fullyParallel: false,
      use: { ...devices['Desktop Chrome'] },
      dependencies: ['admin-agent-users'],
    },
    {
      // After admin tests: configure SMTP (Mailpit) and enable auth providers
      // so chromium tests can use email registration without touching settings.
      name: 'chromium-setup',
      testMatch: /chromium\.setup\.ts/,
      dependencies: [
        'admin',
        'admin-assistant',
        'admin-assistant-runs',
        'admin-assistant-waiting',
        'admin-item-checks',
        'admin-item-findings',
        'admin-assistant-agents-dock',
        'admin-assistant-agent-runs',
        'admin-assistant-agents',
        'admin-assistant-screens',
        'admin-session-agents',
        'admin-agent-users',
        'admin-assistant-steer',
      ],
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
