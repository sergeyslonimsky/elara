import path from "node:path";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig, lazyPlugins } from "vite-plus";

// Generated code and vendored shadcn components are owned by their generators
// (buf, shadcn CLI): neither the formatter nor the linter should rewrite them.
const generated = [
	"dist/**",
	"coverage/**",
	"src/gen/**",
	"src/components/ui/**",
	".pnp.*",
];

export default defineConfig({
	fmt: {
		useTabs: true,
		// Match the previous Biome style so the switch does not reflow the codebase.
		printWidth: 80,
		sortImports: { newlinesBetween: false },
		ignorePatterns: [...generated, "**/*.css"],
	},
	lint: {
		plugins: [
			"eslint",
			"typescript",
			"unicorn",
			"oxc",
			"import",
			"react",
			"jsx-a11y",
			"vitest",
		],
		categories: {
			correctness: "error",
			suspicious: "warn",
		},
		jsPlugins: [{ name: "vite-plus", specifier: "vite-plus/oxlint-plugin" }],
		rules: {
			"vite-plus/prefer-vite-plus-imports": "error",
			// The automatic JSX runtime (react-jsx) needs no React in scope.
			"react/react-in-jsx-scope": "off",
			"vitest/require-mock-type-parameters": "off",
		},
		options: { typeAware: true, typeCheck: true },
		ignorePatterns: generated,
		overrides: [
			{
				files: ["**/*.test.ts", "**/*.test.tsx"],
				rules: { "typescript/no-explicit-any": "off" },
			},
		],
	},
	plugins: lazyPlugins(() => [react(), tailwindcss()]),
	resolve: {
		alias: {
			"@": path.resolve(__dirname, "./src"),
		},
	},
	server: {
		port: 3000,
		proxy: {
			// ConnectRPC services
			"/elara.": {
				target: "http://localhost:8080",
				// Keep Host as localhost:3000 so it matches the browser's
				// Origin: the server refuses cookie-authenticated writes from
				// an origin other than its own.
				changeOrigin: false,
			},
		},
	},
	build: {
		outDir: "dist",
		assetsDir: "assets",
		emptyOutDir: true,
	},
	test: {
		globals: true,
		environment: "happy-dom",
		setupFiles: ["./src/test/setup.ts"],
		css: true,
		reporters: ["default", "junit"],
		outputFile: { junit: "./test-results/junit.xml" },
		coverage: {
			provider: "v8",
			reporter: ["text", "json", "html", "lcov"],
			include: ["src/**/*.{ts,tsx}"],
			exclude: [
				"src/**/*.d.ts",
				"src/test/**",
				"src/**/*.test.{ts,tsx}",
				"src/gen/**",
				"src/components/ui/**",
			],
		},
	},
});
