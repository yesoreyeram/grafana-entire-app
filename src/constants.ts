import pluginJson from './plugin.json';

export const PLUGIN_BASE_URL = `/a/${pluginJson.id}`;

export enum ROUTES {
  Manifests = 'manifests',
  Connections = 'connections',
}

export const prefixRoute = (route: string) => `${PLUGIN_BASE_URL}/${route}`;
