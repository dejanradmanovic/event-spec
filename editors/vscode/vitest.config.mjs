import { defineConfig } from 'vitest/config';

// The end-to-end tests run in VS Code, with mocha: npm run test:e2e.
export default defineConfig({ test: { include: ['test/unit/**/*.test.ts'] } });
