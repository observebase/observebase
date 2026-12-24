import js from "@eslint/js"
import globals from "globals"
import reactHooks from "eslint-plugin-react-hooks"
import reactRefresh from "eslint-plugin-react-refresh"
import tseslint from "typescript-eslint"
import { defineConfig, globalIgnores } from "eslint/config"

import { commentPolicy } from "./eslint-comments.js"

const nativeSelectSelector = {
  selector: "JSXOpeningElement[name.name='select']",
  message:
    "Dropdowns use Select from @/components/ui/select (or Combobox for long lists), never a native select.",
}

const rawHtmlSelectors = [
  {
    selector: "JSXAttribute[name.name='dangerouslySetInnerHTML']",
    message:
      "HTML reaches the page only through the text panel's sanitizer, as React elements.",
  },
  {
    selector:
      "AssignmentExpression > MemberExpression[property.name=/^(innerHTML|outerHTML)$/]",
    message:
      "HTML reaches the page only through the text panel's sanitizer, as React elements.",
  },
  {
    selector: "CallExpression[callee.property.name='insertAdjacentHTML']",
    message:
      "HTML reaches the page only through the text panel's sanitizer, as React elements.",
  },
]

const buttonVariantsSelector = {
  selector:
    "CallExpression[callee.name='buttonVariants']:not(CallExpression[callee.name='cn'] > CallExpression)",
  message:
    "Wrap buttonVariants() in cn() so variant classes override base classes.",
}

const tableElementSelector = {
  selector: "JSXOpeningElement[name.name='table']",
  message: "Tables are a DataGrid from @/components/data-grid/data-grid.",
}

const tableSetupImports = [
  "@/components/table-card",
  "@/components/ui/table",
  "@tanstack/react-table",
].map((name) => ({
  name,
  message: "Tables are a DataGrid from @/components/data-grid/data-grid.",
}))

const enterpriseGridImports = {
  group: [
    "ag-grid-enterprise",
    "ag-grid-enterprise/*",
    "@ag-grid-enterprise/*",
  ],
  message: "Only AG Grid Community is used; no Enterprise module, ever.",
}

const gridImports = {
  group: ["ag-grid-*", "@ag-grid-*/*"],
  message:
    "Only @/components/data-grid imports AG Grid; pass columns to DataGrid.",
}

const enterpriseImports = {
  group: ["**/ee", "**/ee/**"],
  message:
    "Core never imports Enterprise code from ee/; an edition extends core only through the server's pkg/extension.",
}

const apiPathMessage =
  "API paths come from apiBase in @/lib/workspace-base, so a workspace's requests stay under its base."

const apiPathSelectors = [
  { selector: "Literal[value=/^\\x2Fapi\\x2Fv1/]", message: apiPathMessage },
  {
    selector: "TemplateElement[value.raw=/^\\x2Fapi\\x2Fv1/]",
    message: apiPathMessage,
  },
]

function restrictedSyntax({ buttons = true, tables = true, apiPaths = true }) {
  return [
    "error",
    ...(buttons ? [buttonVariantsSelector] : []),
    nativeSelectSelector,
    ...(tables ? [tableElementSelector] : []),
    ...rawHtmlSelectors,
    ...(apiPaths ? apiPathSelectors : []),
  ]
}

const rootApiPaths = ["src/lib/workspace-base.ts", "src/lib/auth.ts"]

const typeChecked = ["src/**/*.{ts,tsx}", "e2e/**/*.ts"]

const tests = ["src/**/*.test.{ts,tsx}", "src/test/**", "e2e/**/*.ts"]

const panelTimeImports = {
  name: "@/lib/time",
  importNames: ["formatDateTime", "formatDateTimeMs", "formatTimeValue"],
  message: "Panels format times with zonedDateTime and the panel's zone.",
}

function restrictedImports({ tables, panelTime }) {
  return [
    "error",
    {
      paths: [
        ...(tables ? tableSetupImports : []),
        ...(panelTime ? [panelTimeImports] : []),
      ],
      patterns: [enterpriseGridImports, gridImports, enterpriseImports],
    },
  ]
}

const notTables = [
  "src/components/date-calendar.tsx",
  "src/panels/text/html.tsx",
  "src/panels/text/html.test.ts",
]

export default defineConfig([
  globalIgnores([
    "dist",
    "dist-panel",
    "playwright-report",
    "test-results",
    "src/routeTree.gen.ts",
    "src/spec/*.gen.ts",
    "src/api/*.gen.ts",
  ]),
  commentPolicy,
  {
    files: ["src/**/*.{ts,tsx}"],
    extends: [
      js.configs.recommended,
      tseslint.configs.recommended,
      reactHooks.configs.flat.recommended,
      reactRefresh.configs.vite,
    ],
    languageOptions: { globals: globals.browser },
    rules: {
      "react-refresh/only-export-components": "off",
      "no-restricted-syntax": restrictedSyntax({}),
      "no-restricted-imports": restrictedImports({
        tables: true,
        panelTime: false,
      }),
    },
  },
  {
    files: [...rootApiPaths, ...tests],
    rules: {
      "no-restricted-syntax": restrictedSyntax({ apiPaths: false }),
    },
  },
  {
    files: typeChecked,
    extends: [tseslint.configs.strictTypeChecked],
    languageOptions: {
      parserOptions: {
        projectService: true,
        tsconfigRootDir: import.meta.dirname,
      },
    },
    rules: {
      "@typescript-eslint/consistent-type-assertions": [
        "error",
        { assertionStyle: "never" },
      ],
      "@typescript-eslint/no-confusing-void-expression": [
        "error",
        { ignoreArrowShorthand: true },
      ],
      "@typescript-eslint/restrict-template-expressions": [
        "error",
        { allowNumber: true },
      ],
      "@typescript-eslint/only-throw-error": [
        "error",
        {
          allow: [
            {
              from: "package",
              package: "@tanstack/router-core",
              name: ["Redirect", "NotFoundError"],
            },
          ],
        },
      ],
    },
  },
  {
    files: tests,
    rules: {
      "@typescript-eslint/consistent-type-assertions": "off",
      "@typescript-eslint/no-non-null-assertion": "off",
      "@typescript-eslint/no-unsafe-class-instance-assignment": "off",
    },
  },
  {
    files: ["src/spec/validate.ts"],
    extends: [tseslint.configs.disableTypeChecked],
  },
  {
    files: ["src/panels/**/*.{ts,tsx}"],
    ignores: ["src/panels/**/*.test.{ts,tsx}"],
    rules: {
      "no-restricted-imports": restrictedImports({
        tables: true,
        panelTime: true,
      }),
    },
  },
  {
    files: ["src/components/ui/**"],
    rules: {
      "no-restricted-syntax": restrictedSyntax({ buttons: false }),
    },
  },
  {
    files: notTables,
    rules: {
      "no-restricted-syntax": restrictedSyntax({ tables: false }),
      "no-restricted-imports": restrictedImports({
        tables: false,
        panelTime: false,
      }),
    },
  },
  {
    files: notTables.filter(
      (file) => file.startsWith("src/panels/") && !/\.test\.tsx?$/.test(file)
    ),
    rules: {
      "no-restricted-imports": restrictedImports({
        tables: false,
        panelTime: true,
      }),
    },
  },
  {
    files: ["src/components/data-grid/**"],
    rules: {
      "no-restricted-imports": [
        "error",
        {
          paths: tableSetupImports,
          patterns: [enterpriseGridImports, enterpriseImports],
        },
      ],
    },
  },
  {
    files: [
      "e2e/**/*.ts",
      "playwright.config.ts",
      "vite.config.ts",
      "vitest.config.ts",
    ],
    extends: [js.configs.recommended, tseslint.configs.recommended],
    languageOptions: { globals: globals.node },
    rules: {
      "no-restricted-imports": ["error", { patterns: [enterpriseImports] }],
    },
  },
  {
    files: ["**/*.{js,mjs}"],
    extends: [js.configs.recommended],
    languageOptions: { globals: globals.node },
    rules: {
      "no-restricted-imports": ["error", { patterns: [enterpriseImports] }],
    },
  },
  {
    files: ["public/**/*.js"],
    extends: [js.configs.recommended],
    languageOptions: { globals: globals.browser, sourceType: "script" },
  },
])
