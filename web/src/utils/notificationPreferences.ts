// Per-project notification toggles, stored as the "notifications" user setting.
// Mirrors model.NotificationPreferences in api/internal/model/notification.go.
export interface NotificationPreferences {
  assigned_to_me: boolean
  any_update_on_watched: boolean
  new_item_created: boolean
  comments_on_assigned: boolean
  comments_on_watched: boolean
  status_changes_intermediate: boolean
  status_changes_final: boolean
  sla_breach: boolean
  blockers_resolved: boolean
}

// Mirrors model.DefaultNotificationPreferences.
export const defaultPreferences: NotificationPreferences = {
  assigned_to_me: true,
  any_update_on_watched: false,
  new_item_created: false,
  comments_on_assigned: false,
  comments_on_watched: false,
  status_changes_intermediate: false,
  status_changes_final: false,
  sla_breach: true,
  blockers_resolved: true,
}

// withNotificationDefaults fills keys missing from saved preferences with their
// defaults, as the API's workers do, so a setting added after a user last saved
// shows its real (default) state.
export function withNotificationDefaults(
  saved: Partial<NotificationPreferences> | null | undefined,
): NotificationPreferences {
  return { ...defaultPreferences, ...(saved ?? {}) }
}
