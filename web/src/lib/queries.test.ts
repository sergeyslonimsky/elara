import { describe, expect, it, vi } from "vite-plus/test";
import {
	invalidate,
	invalidateAllConfigData,
	invalidateAllPATs,
	invalidateUserPATs,
} from "./queries";

vi.mock("@connectrpc/connect-query", () => ({
	createConnectQueryKey: (opts: { input?: unknown }) =>
		opts.input === undefined ? ["mock-key"] : ["mock-key", opts.input],
}));

vi.mock(
	"@/gen/elara/config/v1/config_service-ConfigService_connectquery",
	() => ({
		getConfig: {},
		getConfigHistory: {},
		listConfigs: {},
	}),
);

vi.mock(
	"@/gen/elara/config/v1/schema_service-SchemaService_connectquery",
	() => ({
		getSchema: {},
		listSchemas: {},
	}),
);

vi.mock(
	"@/gen/elara/namespace/v1/namespace_service-NamespaceService_connectquery",
	() => ({
		listNamespaces: {},
	}),
);

vi.mock(
	"@/gen/elara/webhook/v1/webhook_service-WebhookService_connectquery",
	() => ({
		listWebhooks: {},
	}),
);

describe("queries", () => {
	describe("invalidate", () => {
		it("calls client.invalidateQueries once with the correct key", () => {
			const mockClient = { invalidateQueries: vi.fn() };

			invalidate(mockClient as never, "webhooks");

			expect(mockClient.invalidateQueries).toHaveBeenCalledTimes(1);
			expect(mockClient.invalidateQueries).toHaveBeenCalledWith({
				queryKey: ["mock-key"],
			});
		});
	});

	describe("invalidateAllConfigData", () => {
		it("calls client.invalidateQueries three times for configs, config, and configHistory", () => {
			const mockClient = { invalidateQueries: vi.fn() };

			invalidateAllConfigData(mockClient as never);

			expect(mockClient.invalidateQueries).toHaveBeenCalledTimes(3);
		});
	});

	describe("PAT lists", () => {
		it("invalidateUserPATs targets one user's list", () => {
			const mockClient = { invalidateQueries: vi.fn() };

			invalidateUserPATs(mockClient as never, "user-1");

			expect(mockClient.invalidateQueries).toHaveBeenCalledWith({
				queryKey: ["mock-key", { userId: "user-1" }],
			});
		});

		it("invalidateAllPATs refreshes the own and the admin lists", () => {
			const mockClient = { invalidateQueries: vi.fn() };

			invalidateAllPATs(mockClient as never);

			expect(mockClient.invalidateQueries).toHaveBeenCalledTimes(2);
		});
	});
});
