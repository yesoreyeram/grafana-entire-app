// Jest setup provided by Grafana scaffolding
import './.config/jest-setup';

// React's scheduler keeps a MessageChannel port open when one exists, which stops Jest from
// exiting after component tests. Without it the scheduler falls back to timers, which Jest cleans up.
delete global.MessageChannel;
