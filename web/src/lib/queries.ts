import { createConnectQueryKey } from "@connectrpc/connect-query";
import type { useQueryClient } from "@tanstack/react-query";
import {
	getConfig,
	getConfigHistory,
	listConfigs,
} from "@/gen/elara/config/v1/config_service-ConfigService_connectquery";
import {
	getSchema,
	listSchemas,
} from "@/gen/elara/config/v1/schema_service-SchemaService_connectquery";
import {
	getGroup,
	listGroups,
} from "@/gen/elara/group/v1/group_service-GroupService_connectquery";
import { listNamespaces } from "@/gen/elara/namespace/v1/namespace_service-NamespaceService_connectquery";
import {
	listMyPATs,
	listUserPATs,
} from "@/gen/elara/pat/v1/pat_service-PATService_connectquery";
import {
	listMySessions,
	listSessionEvents,
	listUserSessions,
} from "@/gen/elara/session/v1/session_service-SessionService_connectquery";
import { listTokens } from "@/gen/elara/token/v1/token_service-TokenService_connectquery";
import {
	getUser,
	listUsers,
} from "@/gen/elara/user/v1/user_service-UserService_connectquery";
import { listWebhooks } from "@/gen/elara/webhook/v1/webhook_service-WebhookService_connectquery";

export type QueryClient = ReturnType<typeof useQueryClient>;

const queryKeys = {
	webhooks: () =>
		createConnectQueryKey({ schema: listWebhooks, cardinality: undefined }),
	namespaces: () =>
		createConnectQueryKey({ schema: listNamespaces, cardinality: undefined }),
	configs: () =>
		createConnectQueryKey({ schema: listConfigs, cardinality: undefined }),
	config: () =>
		createConnectQueryKey({ schema: getConfig, cardinality: undefined }),
	configHistory: () =>
		createConnectQueryKey({ schema: getConfigHistory, cardinality: undefined }),
	schema: () =>
		createConnectQueryKey({ schema: getSchema, cardinality: undefined }),
	schemas: () =>
		createConnectQueryKey({ schema: listSchemas, cardinality: undefined }),
	groups: () =>
		createConnectQueryKey({ schema: listGroups, cardinality: undefined }),
	group: () =>
		createConnectQueryKey({ schema: getGroup, cardinality: undefined }),
	users: () =>
		createConnectQueryKey({ schema: listUsers, cardinality: undefined }),
	user: () =>
		createConnectQueryKey({ schema: getUser, cardinality: undefined }),
	tokens: () =>
		createConnectQueryKey({ schema: listTokens, cardinality: undefined }),
	myPats: () =>
		createConnectQueryKey({ schema: listMyPATs, cardinality: undefined }),
	userPats: () =>
		createConnectQueryKey({ schema: listUserPATs, cardinality: undefined }),
	mySessions: () =>
		createConnectQueryKey({ schema: listMySessions, cardinality: undefined }),
	userSessions: () =>
		createConnectQueryKey({ schema: listUserSessions, cardinality: undefined }),
	sessionEvents: () =>
		createConnectQueryKey({
			schema: listSessionEvents,
			cardinality: undefined,
		}),
} as const;

type QueryKey = keyof typeof queryKeys;

/**
 * Invalidate one server-side cached query family.
 *
 * Fire-and-forget: the returned Promise from `invalidateQueries` is intentionally
 * discarded — invalidation failures are non-fatal (worst case the cached data
 * stays until the next natural refetch) and we don't want every call site to
 * have to handle them.
 */
export function invalidate(client: QueryClient, key: QueryKey): void {
	void client.invalidateQueries({ queryKey: queryKeys[key]() });
}

/**
 * Invalidate every config-related query in one call — used by mutations that
 * affect both the list and the detail views (lock/unlock, delete, restore).
 */
export function invalidateAllConfigData(client: QueryClient): void {
	invalidate(client, "configs");
	invalidate(client, "config");
	invalidate(client, "configHistory");
}

/**
 * Invalidate one user's PAT list (the admin view on the user page). Used after
 * lifecycle changes of that user (deactivate, reactivate, delete).
 */
export function invalidateUserPATs(client: QueryClient, userId: string): void {
	void client.invalidateQueries({
		queryKey: createConnectQueryKey({
			schema: listUserPATs,
			input: { userId },
			cardinality: undefined,
		}),
	});
}

/**
 * Invalidate every PAT list — the caller's own and any user's — after a
 * revoke: the admin page may be showing the caller's own tokens and vice
 * versa, and the profile page has no user id to compare against.
 */
export function invalidateAllPATs(client: QueryClient): void {
	invalidate(client, "myPats");
	invalidate(client, "userPats");
}

/**
 * Invalidate every session list and the session audit log after a revoke or
 * terminate: the admin page may list the caller's own sessions and vice
 * versa, and every revoke appends an audit event.
 */
export function invalidateAllSessions(client: QueryClient): void {
	invalidate(client, "mySessions");
	invalidate(client, "userSessions");
	invalidate(client, "sessionEvents");
}

/**
 * Invalidate everything affected by a user↔group membership change.
 * Used by UpdateUserGroups, UpdateGroupMembers, CreateUser/Group with initial
 * members, and DeleteUser.
 */
export function invalidateUserGroupGraph(client: QueryClient): void {
	invalidate(client, "users");
	invalidate(client, "user");
	invalidate(client, "groups");
	invalidate(client, "group");
}
