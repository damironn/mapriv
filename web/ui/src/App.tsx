import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom';

declare global {
  interface Window {
    __ADMIN_PATH__?: string;
  }
}

// Server injects the configured admin page path (ADMIN_PATH) into index.html.
const ADMIN_PATH = (typeof window !== 'undefined' && window.__ADMIN_PATH__) || '/admin';
import FreeMail from './pages/FreeMail';
import Admin from './pages/Admin';
import DocsPage from './pages/DocsPage';
import StatusPage from './pages/StatusPage';

export default function App() {
  return (
    <BrowserRouter>
      <Routes>
        <Route path="/" element={<FreeMail />} />
        <Route path="/m/:token" element={<FreeMail />} />
        <Route path={ADMIN_PATH} element={<Admin />} />
        <Route path="/docs" element={<DocsPage />} />
        <Route path="/status" element={<StatusPage />} />
        <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>
    </BrowserRouter>
  );
}
