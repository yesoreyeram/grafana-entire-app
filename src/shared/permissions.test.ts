import { ACTIONS, Permissions, permissionsFrom } from './permissions';

describe('permissionsFrom (UI-FR-11)', () => {
  it.each<[string, string[], Permissions]>([
    ['no permissions', [], { canEditManifests: false, canInspect: false, canCreateConnections: false }],
    [
      'registry writer only',
      [ACTIONS.editRegistry],
      { canEditManifests: true, canInspect: true, canCreateConnections: false },
    ],
    [
      'datasource creator only',
      [ACTIONS.createConnection],
      { canEditManifests: false, canInspect: false, canCreateConnections: true },
    ],
    [
      'both',
      [ACTIONS.editRegistry, ACTIONS.createConnection],
      { canEditManifests: true, canInspect: true, canCreateConnections: true },
    ],
  ])('%s', (_label, granted, want) => {
    expect(permissionsFrom((action) => granted.includes(action))).toEqual(want);
  });

  it('checks the RBAC actions Grafana enforces on the settings and datasource APIs', () => {
    expect(ACTIONS).toEqual({ editRegistry: 'plugins:write', createConnection: 'datasources:create' });
  });
});
