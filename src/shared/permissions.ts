// What the signed-in user may change, from their Grafana RBAC actions (UI-FR-11).
//
// The UI hides actions the user can't take; Grafana's settings and datasource APIs still enforce
// the same permissions on the server.
import { hasPermission } from '@grafana/runtime';

/** RBAC actions behind each write in the app. */
export const ACTIONS = {
  /** Writing the app's settings, which hold the manifest registry (REG-NFR-04). */
  editRegistry: 'plugins:write',
  /** Creating a datasource, which is what a connection is. */
  createConnection: 'datasources:create',
} as const;

export interface Permissions {
  /** Save drafts, publish, restore, delete and add sample manifests. */
  canEditManifests: boolean;
  /** See what an upstream returned, in the Test tab: the rule of manifest edits (SEC-INSP-01). */
  canInspect: boolean;
  /** Create connections from a published manifest. */
  canCreateConnections: boolean;
}

/** Evaluates the app's permissions with the given action check (injected for tests). */
export function permissionsFrom(check: (action: string) => boolean): Permissions {
  const canEditManifests = check(ACTIONS.editRegistry);
  return {
    canEditManifests,
    canInspect: canEditManifests,
    canCreateConnections: check(ACTIONS.createConnection),
  };
}

/** The signed-in user's permissions in the app. They are fixed for the page load. */
export function usePermissions(): Permissions {
  return permissionsFrom(hasPermission);
}

/** Shown in place of write actions to users who can't edit manifests. */
export const READ_ONLY_TITLE = 'Read-only access';
export const READ_ONLY_MESSAGE =
  'You can view manifests and test them, but not change them. Ask an administrator for edit access.';
