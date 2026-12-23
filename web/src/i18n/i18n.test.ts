import { describe, it, expect } from 'vitest'
import en from './en.json'
import ar from './ar.json'
import de from './de.json'
import es from './es.json'
import fr from './fr.json'
import ja from './ja.json'
import ko from './ko.json'
import pt from './pt.json'
import zh from './zh.json'

const translations: Record<string, Record<string, string>> = {
  ar, de, es, fr, ja, ko, pt, zh,
}

const enKeys = Object.keys(en).sort()

// Keys where the translated value is legitimately the same as English.
// Includes brand names, technical terms, cognates, and format-only strings.
const SAME_VALUE_ALLOWED = new Set([
  // Brand / proper nouns / loanwords identical across languages
  'loom.title',
  'itemChecks.problems.quoted', // pt, ko: the same curly quotes and colon as English
  'assistant.version', // "Claude Code {{version}}": a product name and a number
  'agent.turns.claude',
  'memories.author.claude', // the product name
  'memories.actor.claude', // the product name
  'memories.author.curation', // fr: "Curation" is the French word too
  'agentJobs.label', // de: "Jobs" is the German word too
  'memories.graph.title', // de: "Graph" is the German word too
  'workitems.view.graph', // de: "Graph" is the German word too
  'sidebar.graph', // de: "Graph" is the German word too
  'common.viaAgent', // fr, pt: "via {{name}}" is the same phrase as English
  'workitems.graph.links.parent', // fr: "Parent" is the French word too
  'workitems.graph.card.details', // de: "Details" is the German word too
  'workitems.graph.card.agentHeading', // de, fr: "Agent" is the word there too, as in agent.indicator.label
  'workitems.graph.card.descriptionHeading', // fr: "Description" is the French word too
  'itemChecks.problems.description', // fr: "Description" is the French word too
  'assistant.workflowCard.transitions', // fr: "Transitions" is the French word too
  'assistant.workflowCard.position', // fr: "position {{n}}" is the French phrase too
  'workitems.graph.card.repositoriesHeading', // de: the loanword "Repositories", as in repositories.url
  'memories.graph.summary', // "{{entities}} · {{facts}}": format only, the words are in the count keys
  'labels.more', // "+{{count}}": format only, no words to translate
  'labels.field', // de: the loanword "Labels", as in workitems.form.labels
  'labels.form.name', // de: "Name" is the word there too
  'labels.group.global', // de, es, fr, pt: "Global" is the word there too
  'labels.group.repository', // de: the loanword "Repository" before the owner's name
  'admin.sidebar.labels', // de: the loanword "Labels", as in labels.field
  'labels.tab', // de: the loanword "Labels", as in labels.field
  'workitems.filters.labels', // de: the loanword "Labels", as in labels.field
  'labels.bulk.button', // de: the loanword "Labels", as in labels.field
  'labels.manager.items_one', // pt: "{{count}} item" is the Portuguese word too
  'labels.manager.ownerGlobal', // de, es, fr, pt: "Global" is the word there too
  'labels.where.global', // de, es, fr, pt: "Global" is the word there too
  'labels.where.repository', // de: the loanword "Repository" before the owner's name
  'agentEnv.owner.repository', // de: the loanword "Repository", as in labels.where.repository
  'agentEnv.form.name', // de: "Name" is the word there too, as in labels.form.name
  'workflows.newStatus.name', // de: "Name" is the word there too, as in labels.form.name
  'agent.indicator.label', // "Agent: {{status}}": "Agent" is the German word too
  'agent.indicator.named', // "{{name}}: {{status}}": format only, the words are the agent's name and the status
  'agent.runAs.plain', // de, fr: "Agent" is the word there too, as in agent.indicator.label
  'users.agentTag', // de, fr: as agent.runAs.plain
  'sidebar.agents', // "Agents" is the French word too
  'admin.sidebar.assistantAgents', // fr: "Agents" is the French word too, as in sidebar.agents
  'sidebar.ci', // the abbreviation, the same in every locale
  'ci.title', // as in sidebar.ci
  'ci.settings.title', // the product name "GitHub CI", the same in every locale
  'repositories.loom.originGitHub', // the product name, the same in every locale
  'repositories.loom.originWeaver', // the product name, the same in every locale
  'ci.sync.repoError', // "{{repo}}: {{error}}": format only, the words are in the error, as in issues.sync.repoError
  'ci.column.repository', // de: the loanword "Repository", as in issues.filter.repository
  'ci.filter.repository', // de: as in ci.column.repository
  'ci.run.repository', // de: as in ci.column.repository
  'ci.column.branch', // de, pt: git's own word "Branch", as in pullRequests.column.branches
  'ci.filter.branch', // de, pt: as in ci.column.branch
  'ci.run.branch', // de, pt: as in ci.column.branch
  'ci.column.commit', // de, es, fr, pt: the loanword "Commit", as in pullRequests.tab.commits
  'ci.run.commit', // de, es, fr, pt: as in ci.column.commit
  'ci.run.jobs', // de, es, fr, pt: GitHub's "Jobs", the loanword there too, as in agentJobs.label
  'ci.state.neutral', // de, es: "Neutral" is the word there too
  'sidebar.pullRequests', // pt: "Pull requests", the locale term for "pull request" is the English one
  'pullRequests.filter.repository', // de: the loanword "Repository", as in issues.filter.repository
  'pullRequests.title', // pt: as in sidebar.pullRequests
  'tabs.pullRequests', // pt: as in sidebar.pullRequests
  'pullRequests.open.session', // fr: "Session" is the French word too
  'pullRequests.open.description', // fr: "Description" is the French word too
  'pullRequests.column.pullRequest', // pt: "Pull request", as in sidebar.pullRequests
  'pullRequests.column.branches', // de, fr, pt: "Branches" is the loanword there too
  'pullRequests.github.link', // "GitHub #{{number}}": a product name and a number, the same in every locale
  'pullRequests.github.number', // as pullRequests.github.link
  'pullRequests.tab.conversation', // fr: "Conversation" is the French word too
  'pullRequests.tab.commits', // de, es, fr, pt: "Commits" is the loanword there too, as in agent.where.onBase
  'pullRequests.sidebar.commits', // de, es, fr, pt: as in pullRequests.tab.commits
  'pullRequests.sidebar.head', // de, es, fr, pt: "Head" is git's own term, as in agent.where.onBase
  'pullRequests.sidebar.session', // fr: "Session" is the French word too
  'pullRequests.sidebar.sessionItem', // fr: "session" is the French word too
  'agentDock.title', // "Agents" is the French word too
  'agents.title',
  'agents.column.actions', // fr: "Actions" is the French word too
  'dock.topLine.pullRequest', // "PR #{{number}}": the abbreviation developers use in every locale but Arabic
  'agents.column.repository', // "Repository" in German
  'agents.column.status', // "Status" in German and Portuguese
  'admin.authentication.discord.title',
  'admin.authentication.google.title',
  'admin.authentication.github.title',
  'admin.authentication.microsoft.title',
  'brand.name',
  'search.entityType.team',
  'sidebar.support',
  'workitems.filters.allRepositories', // de: the loanword "Repository"
  'repositories.url', // de: the loanword "Repository"
  'repositories.code.branches', // de, fr, pt: git's own word "Branches"
  'repositories.code.tags', // de, pt: git's own word "Tags"
  'scope.global', // de, es, fr, pt: "Global" is the word there too
  'assistantSkills.scope.global', // de, es, fr, pt: "Global" is the word there too
  'assistantSkills.scope.user', // es: "Personal" is the word there too
  'assistantSkills.version', // "v{{version}}": an abbreviation and a number
  'assistantSkills.weaver', // the product name
  'assistantSkills.form.name', // de: "Name" is the word there too
  'assistantSkills.form.description', // fr: "Description" is the word there too
  'assistantSkills.form.body', // fr: "Instructions" is the word there too
  'assistantSkills.form.bodyCounter', // es, pt: "bytes" is the word there too
  'assistantAgents.form.name', // de: "Name" is the word there too
  'assistantAgents.form.description', // fr: "Description" is the word there too
  'assistantAgents.form.instructions', // fr: "Instructions" is the word there too
  'assistantAgents.form.instructionsCounter', // es, pt: "bytes" is the word there too
  'agentDocuments.design', // de, pt: "Design" is the word there too
  'agentDocuments.plan', // de, es, fr: "Plan" is the word there too
  'agentDocuments.pick', // fr: "Document" is the French word too
  'tabs.documents', // fr: "Documents" is the French word too
  'agentDocuments.session', // fr: "Session" is the French word too
  'agentDocuments.sessionOption', // "{{title}} · {{date}}": format only, the words are the session's own

  // Placeholder examples (emails, domains, format strings)
  'repositories.urlPlaceholder',
  'admin.integrations.smtp.fromAddressPlaceholder',
  'admin.integrations.smtp.fromNamePlaceholder',
  'admin.integrations.smtp.imapHostPlaceholder',
  'admin.integrations.smtp.smtpHostPlaceholder',
  'admin.integrations.smtp.usernamePlaceholder',
  'admin.integrations.smtp.encryptionStarttls',
  'admin.integrations.modelProvider.apiKeyPlaceholder', // "sk-ant-…": the key's own prefix
  'sla.durationPlaceholder',
  'timeTracking.durationPlaceholder',
  'projects.create.keyPlaceholder',

  // Format-only strings (only interpolation variables, no translatable words)
  'common.autoRefresh5s',
  'common.autoRefresh10s',
  'common.autoRefresh30s',
  'common.autoRefresh1m',
  'common.autoRefresh5m',
  'milestones.timeEstimated',
  'milestones.timeSpent',
  'milestones.timeProgress',
  'namespaces.limitCounter',
  'projects.limitCounter',
  'projects.overview.range_24h',
  'projects.overview.range_3d',
  'projects.overview.range_7d',
  'sla.mode24x7',

  // Namespace limit keys (English placeholders in non-English files)
  'admin.general.namespaceLimit.title',
  'admin.general.namespaceLimit.label',
  'admin.general.namespaceLimit.help',
  'admin.general.namespaceLimit.saved',
  'admin.users.maxNamespacesDefault',
  'admin.users.maxNamespacesHelp',
  'namespaces.limitReached',

  // Technical terms / loanwords commonly kept in target languages
  'activity.fields.description',
  'activity.fields.labels',
  'activity.fields.status',
  'activity.fields.type',
  'admin.general.title',
  'admin.sidebar.general',
  'admin.sidebar.workflows',
  'admin.titleShort',
  'admin.users.name',
  'admin.users.status',
  'admin.workflows.title',
  'admin.workflowActions.back', // de, fr: "Workflows" is the loanword, as in admin.workflows.title
  'admin.workflowActions.count_one', // fr: "{{count}} action" is the French word too
  'admin.workflowActions.count_other', // fr: "{{count}} actions" is the French word too
  'admin.workflowActions.fields.description', // fr: "Description" is the French word too
  'admin.workflowActions.fields.labels', // de: the loanword "Labels", as in workitems.form.labels
  'admin.workflowActions.fields.relations', // fr: "Relations" is the French word too
  'admin.workflowActions.fields.repositories', // de: the loanword "Repositories", as in repositories.url
  'admin.workflowActions.prompt', // de, es, fr, pt: "Prompt" is the loanword, as in admin.workflowActions.noPrompt
  'admin.workflowActions.promptOptionalRun', // de: "Prompt (optional)": the loanword, as in admin.workflowActions.prompt
  'admin.workflowActions.skillOptional', // de: "Skill (optional)": the loanword, as in assistant.skills.shared
  'admin.workflowActions.agent', // de, fr: "Agent" is the word there too, as in workitems.graph.card.agentHeading
  'assistant.actionCard.skillName', // de: "Skill" is the loanword, as in assistant.skills.shared
  'assistant.actionCard.agent', // de, fr: "Agent" is the word there too, as in admin.workflowActions.agent
  'issues.sync.repoError', // "{{repo}}: {{error}}": format only, the words are in the error
  'issues.filter.repository', // de: "Repository" is the German loanword, as in repositories.url
  'issues.filter.label', // de: "Label" is the German loanword, as in workitems.form.labels
  'issues.labels', // de: the loanword "Labels", as in workitems.form.labels
  'common.description',
  'common.experimental',
  'escalation.name',
  'escalation.teamsSection',
  'common.system',
  'milestone.dashboard.totalItems',
  'milestones.name',
  'preferences.apiKeys.expiration',
  'preferences.apiKeys.permissions',
  'preferences.fontSizes.normal',
  'preferences.notifications.title',
  'preferences.sidebar.notifications',
  'preferences.themes.system',
  'projects.create.description',
  'projects.create.name',
  'projects.overview.bugs',
  'projects.overview.tickets',
  'projects.overview.total',
  'projects.settings.general',
  'projects.settings.workflows',
  'projects.table.name',
  'projects.table.total',
  'shortcuts.actions',
  'shortcuts.general',
  'shortcuts.navigation',
  'sidebar.menu',
  'sidebar.workflows',
  'sla.columnHeader',
  'sla.status',
  'tabs.relations',
  'timeTracking.date',
  'timeTracking.minutes',
  'user.sidebar.feed',
  'welcome.feed.title',
  'welcome.workflows.title',
  'workflows.title',
  'workflows.transitions',
  'workitems.detail.description',
  'workitems.filters.allStatuses',
  'workitems.filters.allTypes',
  'workitems.form.description',
  'workitems.form.labels',
  'workitems.form.status',
  'workitems.form.type',
  'workitems.sort.status',
  'workitems.sort.type',
  'workitems.statuses.backlog',
  'workitems.table.id',
  'workitems.table.status',
  'workitems.table.type',
  'workitems.types.bug',
  'workitems.types.epic',
  'workitems.types.feedback',
  'workitems.types.ticket',
  'workitems.view.board',
  'workitems.visibilities.portal',
  'workitems.visibilities.public',

  // "Color" is identical in English and Spanish
  'namespaces.color',

  // Teams/Queues: "Teams"/"Name" identical in German; "Support"/"Feedback"/"General"/"Type"/"Public"/"Position" are cognates
  'sidebar.teams',
  'namespaces.tab.general',
  'projects.settings.tab.general',
  'projects.settings.tab.teams',
  'teams.title',
  'teams.name',
  'queues.name',
  'queues.type',
  'queues.types.support',
  'queues.types.feedback',
  'queues.types.general',
  'queues.general',
  'queues.isPublic',
  'queues.public',
  'queues.categories.name',
  'queues.categories.position',

  // On-call: "Participants" is a cognate in French
  'teams.oncall.participants',

  // Portal: "Status", "Priority" are cognates in many languages
  'portal.status',
  'portal.priority',
  'portal.category',
  'portal.queue',
  'portal.ticketDescription',

  // Directory column headers: "Status" is a cognate in German and Portuguese
  'admin.directory.col.status',

  // The dock's tab row and pin: "Agent" is the word in German and French too
  'dock.tabs.agent',
  'dock.pin.agent',

  // A session's per-model cost line: a model name, a colon and a dollar figure, with no words
  'agent.cost.detail.model',

  // The server log: the word is the same in English and the language named
  'logs.kind.api', // "API" is the same word in every language
  'logs.filter.status', // de, pt: "Status" is the word there too
  'logs.detail.field.status', // de, pt: "Status" is the word there too
  'logs.filter.namespace', // pt: the loanword "Namespace"
  'logs.detail.field.namespace', // pt: the loanword "Namespace"
  'logs.filter.item', // pt: "Item" is the word there too
  'logs.detail.field.item', // pt: "Item" is the word there too
  'logs.outcome.ok', // de, fr, pt: "OK" is the word there too
  'logs.actor.system', // de: "System" is the German word too
  'logs.detail.field.name', // de: "Name" is the word there too, as in labels.form.name
  'logs.column.actor', // es: "Actor" is the Spanish word too
  'logs.filter.actor', // es: "Actor" is the Spanish word too
  'logs.detail.field.actor', // es: "Actor" is the Spanish word too
  'logs.outcome.error', // es: "Error" is the Spanish word too
  'logs.detail.field.error', // es: "Error" is the Spanish word too
  'logs.filter.session', // fr: "Session" is the French word too
  'logs.kind.action', // fr: "Action" is the French word too
  'logs.actor.assistant', // fr: "Assistant" is the French word too
  'logs.detail.field.source', // fr: "Source" is the French word too
])

describe('i18n completeness', () => {
  for (const [lang, data] of Object.entries(translations)) {
    describe(lang, () => {
      it('has no missing keys', () => {
        const langKeys = new Set(Object.keys(data))
        const missing = enKeys.filter((k) => !langKeys.has(k))
        expect(missing, `Missing keys in ${lang}`).toEqual([])
      })

      it('has no extra keys', () => {
        const enKeySet = new Set(enKeys)
        const extra = Object.keys(data).filter((k) => !enKeySet.has(k))
        expect(extra, `Extra keys in ${lang}`).toEqual([])
      })

      it('preserves interpolation placeholders', () => {
        const placeholderRe = /\{\{(\w+)\}\}/g
        const mismatched: string[] = []

        for (const key of enKeys) {
          if (!(key in data)) continue
          const enPlaceholders = [...(en as Record<string, string>)[key].matchAll(placeholderRe)]
            .map((m) => m[1])
            .sort()
          const langPlaceholders = [...data[key].matchAll(placeholderRe)]
            .map((m) => m[1])
            .sort()

          if (JSON.stringify(enPlaceholders) !== JSON.stringify(langPlaceholders)) {
            mismatched.push(
              `${key}: expected {{${enPlaceholders.join(', ')}}} but got {{${langPlaceholders.join(', ')}}}`
            )
          }
        }

        expect(mismatched, `Placeholder mismatches in ${lang}`).toEqual([])
      })

      it('preserves HTML-like tags for Trans component', () => {
        const tagRe = /<(\w+)>/g
        const mismatched: string[] = []

        for (const key of enKeys) {
          if (!(key in data)) continue
          const enTags = [...(en as Record<string, string>)[key].matchAll(tagRe)]
            .map((m) => m[1])
            .sort()
          const langTags = [...data[key].matchAll(tagRe)]
            .map((m) => m[1])
            .sort()

          if (JSON.stringify(enTags) !== JSON.stringify(langTags)) {
            mismatched.push(
              `${key}: expected <${enTags.join(', ')}> but got <${langTags.join(', ')}>`
            )
          }
        }

        expect(mismatched, `Tag mismatches in ${lang}`).toEqual([])
      })

      it('has no untranslated values (same as English)', () => {
        const untranslated = Object.entries(data)
          .filter(([k, v]) => (en as Record<string, string>)[k] === v && !SAME_VALUE_ALLOWED.has(k))
          .map(([k]) => k)
        expect(untranslated, `Untranslated keys in ${lang}`).toEqual([])
      })

      it('has no empty values', () => {
        const empty = Object.entries(data)
          .filter(([, v]) => v.trim() === '')
          .map(([k]) => k)
        expect(empty, `Empty values in ${lang}`).toEqual([])
      })
    })
  }
})
