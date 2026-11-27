import tseslint from 'typescript-eslint';

export default tseslint.config(
  {
    ignores: ['dist/**', 'bindings/**', 'node_modules/**'],
  },
  ...tseslint.configs.recommended,
  {
    files: ['src/features/**/*', 'src/lib/**/*', 'src/App.tsx'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          patterns: [
            {
              group: ['@base-ui/*'],
              message:
                'Route A violation: import UI primitives from @/components/ui instead of @base-ui/* directly.',
            },
          ],
        },
      ],
    },
  },
);
