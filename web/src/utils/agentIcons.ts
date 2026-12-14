// The icons an assistant agent can have. The server stores a lucide icon name
// (api/internal/assistant/agents.go AgentIcons) and the dock draws it here.
// Imports only lucide and the client-free wire types, so Vitest can load it.

import {
  BookOpen,
  ClipboardList,
  Compass,
  GraduationCap,
  Lightbulb,
  MessageCircle,
  MessageSquare,
  PenTool,
  Scale,
  Search,
  ShieldCheck,
  Sparkles,
  Wrench,
  type LucideIcon,
} from 'lucide-react'
import { ASSISTANT_AGENT_KEY, type AssistantAgentRef } from '@/api/assistantTypes'

/** The icon of an agent with none, or one this build doesn't know: in no agent's set, and never Bot, which marks loom agent sessions. */
export const FALLBACK_AGENT_ICON: LucideIcon = MessageSquare

const ICONS: Record<string, LucideIcon> = {
  sparkles: Sparkles,
  'pen-tool': PenTool,
  scale: Scale,
  search: Search,
  'book-open': BookOpen,
  lightbulb: Lightbulb,
  wrench: Wrench,
  'clipboard-list': ClipboardList,
  'message-circle': MessageCircle,
  compass: Compass,
  'shield-check': ShieldCheck,
  'graduation-cap': GraduationCap,
}

/** The component for an agent's icon name; the fallback for an unknown, empty or missing name. */
export function agentIcon(name: string | undefined): LucideIcon {
  return name !== undefined && Object.hasOwn(ICONS, name) ? ICONS[name] : FALLBACK_AGENT_ICON
}

/** The Assistant's default name, as the migration that ships it writes it (api/internal/assistant/agents.go). */
const ASSISTANT_DEFAULT_NAME = 'Assistant'

/**
 * The agent's name as the dock shows it: the Assistant under its default name reads `assistantTitle`
 * (t('assistant.title')), so a translated UI keeps today's label; any other name shows as typed.
 */
export function agentLabel(agent: Pick<AssistantAgentRef, 'key' | 'name'>, assistantTitle: string): string {
  return agent.key === ASSISTANT_AGENT_KEY && agent.name === ASSISTANT_DEFAULT_NAME ? assistantTitle : agent.name
}
