import { create } from "@bufbuild/protobuf";
import { AbilityBuilder, createMongoAbility, subject } from "@casl/ability";
import { describe, expect, it } from "vite-plus/test";
import {
	PermissionAction,
	PermissionAssignmentSchema,
	PermissionObject,
} from "@/gen/elara/common/v1/permission_pb";
import { GroupSchema } from "@/gen/elara/group/v1/group_pb";
import {
	type AppAbility,
	buildAbility,
	canManageGroup,
	namespaceSubject,
} from "./ability";

const pa = (
	object: PermissionObject,
	action: PermissionAction,
	domain: string,
) => create(PermissionAssignmentSchema, { object, action, domain });

describe("buildAbility", () => {
	it("returns empty ability for empty permissions", () => {
		const ability = buildAbility([]);
		expect(ability.can("read", "Namespace")).toBe(false);
	});

	it("handles superadmin wildcard (ALL, ALL, *)", () => {
		const ability = buildAbility([
			pa(PermissionObject.ALL, PermissionAction.ALL, "*"),
		]);
		expect(ability.can("read", "Namespace")).toBe(true);
		expect(ability.can("write", "Group")).toBe(true);
		expect(ability.can("write", "all")).toBe(true);
		expect(ability.can("create", "Namespace")).toBe(true);
		expect(ability.can("create", "all")).toBe(true);
	});

	it("handles explicit (Namespace, CREATE, *) rule", () => {
		const ability = buildAbility([
			pa(PermissionObject.NAMESPACE, PermissionAction.CREATE, "*"),
		]);
		expect(ability.can("create", "Namespace")).toBe(true);
		expect(ability.can("write", "Namespace")).toBe(false);
		expect(ability.can("create", "Group")).toBe(false);
	});

	it("handles explicit (Client, CREATE, prod) rule", () => {
		const ability = buildAbility([
			pa(PermissionObject.CLIENT, PermissionAction.CREATE, "prod"),
		]);
		expect(ability.can("create", subject("Client", { domain: "prod" }))).toBe(
			true,
		);
		expect(ability.can("create", subject("Client", { domain: "dev" }))).toBe(
			false,
		);
		// create is independent of write/read.
		expect(ability.can("write", subject("Client", { domain: "prod" }))).toBe(
			false,
		);
	});

	it("handles global wildcard domain", () => {
		const ability = buildAbility([
			pa(PermissionObject.NAMESPACE, PermissionAction.READ, "*"),
		]);
		expect(ability.can("read", "Namespace")).toBe(true);
		expect(ability.can("read", subject("Namespace", { domain: "any" }))).toBe(
			true,
		);
		expect(ability.can("write", "Namespace")).toBe(false);
	});

	it("handles explicit domain rules with write⊇read", () => {
		const ability = buildAbility([
			pa(PermissionObject.NAMESPACE, PermissionAction.WRITE, "prod"),
		]);
		expect(ability.can("write", subject("Namespace", { domain: "prod" }))).toBe(
			true,
		);
		expect(ability.can("write", subject("Namespace", { domain: "dev" }))).toBe(
			false,
		);
		// write implies read on the same domain (mirrors domain.ActionGrants).
		expect(ability.can("read", subject("Namespace", { domain: "prod" }))).toBe(
			true,
		);
		expect(ability.can("read", subject("Namespace", { domain: "dev" }))).toBe(
			false,
		);
	});

	it("handles PermissionAction.ALL for specific domain", () => {
		const ability = buildAbility([
			pa(PermissionObject.NAMESPACE, PermissionAction.ALL, "app-1"),
		]);
		expect(ability.can("read", subject("Namespace", { domain: "app-1" }))).toBe(
			true,
		);
		expect(
			ability.can("write", subject("Namespace", { domain: "app-1" })),
		).toBe(true);
		expect(
			ability.can("create", subject("Namespace", { domain: "app-1" })),
		).toBe(true);
		expect(
			ability.can("delete", subject("Namespace", { domain: "app-1" })),
		).toBe(true);
	});
});

describe("namespaceSubject", () => {
	// Grants come from the server with the "namespace:<name>" domain
	// (domain.NamespaceResource), so checks must build the same domain.
	it("matches a namespace-scoped grant as the server sends it", () => {
		const ability = buildAbility([
			pa(PermissionObject.NAMESPACE, PermissionAction.WRITE, "namespace:prod"),
		]);
		expect(ability.can("write", namespaceSubject("prod"))).toBe(true);
		expect(ability.can("read", namespaceSubject("prod"))).toBe(true);
		expect(ability.can("write", namespaceSubject("dev"))).toBe(false);
		// A bare-name check matches no scoped grant: the bug this helper fixes.
		expect(ability.can("write", subject("Namespace", { domain: "prod" }))).toBe(
			false,
		);
	});

	it("keeps names that differ only in case or hold separators apart", () => {
		const ability = buildAbility([
			pa(PermissionObject.NAMESPACE, PermissionAction.READ, "namespace:MyApp"),
			pa(PermissionObject.NAMESPACE, PermissionAction.READ, "namespace:a:b"),
		]);
		expect(ability.can("read", namespaceSubject("MyApp"))).toBe(true);
		expect(ability.can("read", namespaceSubject("myapp"))).toBe(false);
		expect(ability.can("read", namespaceSubject("a:b"))).toBe(true);
		expect(ability.can("read", namespaceSubject("a"))).toBe(false);
	});

	it("is matched by a global grant", () => {
		const ability = buildAbility([
			pa(PermissionObject.NAMESPACE, PermissionAction.READ, "*"),
		]);
		expect(ability.can("read", namespaceSubject("anything"))).toBe(true);
	});
});

describe("canManageGroup", () => {
	it("returns false when group is system", () => {
		const { can, build } = new AbilityBuilder<AppAbility>(createMongoAbility);
		can("write", "Group", { domain: "group:g1" });
		const ability = build();
		const group = create(GroupSchema, {
			name: "g1",
			isSystem: true,
		});
		expect(canManageGroup(ability, group)).toBe(false);
	});

	it("returns true when ability has write Group { domain: 'group:<name>' } and group is not system", () => {
		const { can, build } = new AbilityBuilder<AppAbility>(createMongoAbility);
		can("write", "Group", { domain: "group:g1" });
		const ability = build();
		const group = create(GroupSchema, {
			name: "g1",
			isSystem: false,
		});
		expect(canManageGroup(ability, group)).toBe(true);
	});

	it("returns false when ability lacks the rule", () => {
		const { build } = new AbilityBuilder<AppAbility>(createMongoAbility);
		const ability = build();
		const group = create(GroupSchema, {
			name: "g1",
			isSystem: false,
		});
		expect(canManageGroup(ability, group)).toBe(false);
	});
});
