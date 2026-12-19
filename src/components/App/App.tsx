import React from 'react';
import { Route, Routes } from 'react-router-dom';
import { AppRootProps } from '@grafana/data';
import { ROUTES } from '../../constants';

const ManifestsPage = React.lazy(() => import('../../pages/ManifestsPage'));
const ManifestPage = React.lazy(() => import('../../pages/ManifestPage'));
const ConnectionsPage = React.lazy(() => import('../../pages/ConnectionsPage'));

function App(_: AppRootProps) {
  return (
    <Routes>
      <Route path={`${ROUTES.Manifests}/:name`} element={<ManifestPage />} />
      <Route path={ROUTES.Connections} element={<ConnectionsPage />} />
      <Route path="*" element={<ManifestsPage />} />
    </Routes>
  );
}

export default App;
