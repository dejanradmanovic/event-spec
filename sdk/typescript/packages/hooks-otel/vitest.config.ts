import { defineConfig } from 'vitest/config';
import { resolve } from 'path';

export default defineConfig({
  resolve: {
    alias: {
      '@dejanradmanovic/event-spec-api': resolve(__dirname, '../api/src/index.ts'),
      '@dejanradmanovic/event-spec-provider': resolve(__dirname, '../provider-event-spec/src/index.ts'),
    },
  },
  test: {
    environment: 'node',
    coverage: {
      provider: 'v8',
      include: ['src/**/*.ts'],
      exclude: ['src/**/*.test.ts'],
    },
  },
});
