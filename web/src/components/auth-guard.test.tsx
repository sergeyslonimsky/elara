import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { render, screen } from "@testing-library/react";
import { Route, Routes, useLocation } from "react-router";
import { describe, expect, it, vi } from "vite-plus/test";
import { buildAbility } from "@/auth/ability";
import type { AuthContextType } from "@/components/auth-provider";
import { AuthType } from "@/gen/elara/auth/v1/auth_pb";
import { GetCapabilitiesResponseSchema } from "@/gen/elara/capabilities/v1/capabilities_service_pb";
import { MeResponseSchema } from "@/gen/elara/profile/v1/profile_service_pb";
import { TestProviders } from "@/test/test-utils";
import { AuthGuard } from "./auth-guard";

const authenticatedUser = create(MeResponseSchema, {
	name: "Admin",
	email: "admin@elara.local",
	permissions: [],
	passwordChangeRequired: false,
	picture: "",
});

const allCapabilitiesEnabled = create(GetCapabilitiesResponseSchema, {
	etcdTokenAuthEnabled: true,
	userManagementEnabled: true,
});

function LocationProbe() {
	const { pathname, search } = useLocation();
	return <output aria-label="location">{pathname + search}</output>;
}

function TestApp() {
	return (
		<Routes>
			<Route element={<AuthGuard />}>
				<Route
					path="/login"
					element={
						<>
							<div>Login Page</div>
							<LocationProbe />
						</>
					}
				/>
				<Route
					path="/change-password"
					element={
						<>
							<div>Change Password Page</div>
							<LocationProbe />
						</>
					}
				/>
				<Route
					path="/auth/cli"
					element={
						<>
							<div>CLI Page</div>
							<LocationProbe />
						</>
					}
				/>
				<Route path="/auth/callback" element={<div>Callback Page</div>} />
				<Route path="/" element={<div>Dashboard</div>} />
				<Route path="/webhooks" element={<div>Webhooks Page</div>} />
				<Route path="/config/*" element={<div>Config Page</div>} />
				<Route path="/config-new/*" element={<div>Config Page</div>} />
				<Route path="/config-edit/*" element={<div>Config Page</div>} />
				<Route path="*" element={<div>Not Found</div>} />
			</Route>
		</Routes>
	);
}

function authed(passwordChangeRequired = false): AuthContextType {
	return {
		state: {
			status: "authenticated",
			authType: AuthType.BASIC,
			user: create(MeResponseSchema, {
				...authenticatedUser,
				passwordChangeRequired,
			}),
			ability: buildAbility([]),
			capabilities: allCapabilitiesEnabled,
		},
		logout: vi.fn(),
	};
}

function renderAt(path: string, authContext: AuthContextType) {
	render(
		<TestProviders initialEntries={[path]} authContext={authContext}>
			<TestApp />
		</TestProviders>,
	);
}

describe("AuthGuard", () => {
	it("shows loader when state is loading", () => {
		const authContext: AuthContextType = {
			state: { status: "loading" },
			logout: vi.fn(),
		};
		render(
			<TestProviders initialEntries={["/"]} authContext={authContext}>
				<TestApp />
			</TestProviders>,
		);
		expect(screen.getByRole("status", { name: "Loading" })).toBeInTheDocument();
	});

	it("shows error UI with retry button when state is error", () => {
		const authContext: AuthContextType = {
			state: {
				status: "error",
				error: new ConnectError("Server unavailable", Code.Unavailable),
			},
			logout: vi.fn(),
		};
		render(
			<TestProviders initialEntries={["/"]} authContext={authContext}>
				<TestApp />
			</TestProviders>,
		);
		expect(screen.getByText(/Server unavailable/)).toBeInTheDocument();
		expect(screen.getByRole("button", { name: "Retry" })).toBeInTheDocument();
	});

	it("allows anonymous access to public paths like /login", () => {
		const authContext: AuthContextType = {
			state: { status: "anonymous", authType: AuthType.BASIC },
			logout: vi.fn(),
		};
		render(
			<TestProviders initialEntries={["/login"]} authContext={authContext}>
				<TestApp />
			</TestProviders>,
		);
		expect(screen.getByText("Login Page")).toBeInTheDocument();
	});

	it("redirects anonymous user from protected route to /login", () => {
		const authContext: AuthContextType = {
			state: { status: "anonymous", authType: AuthType.BASIC },
			logout: vi.fn(),
		};
		render(
			<TestProviders initialEntries={["/"]} authContext={authContext}>
				<TestApp />
			</TestProviders>,
		);
		expect(screen.getByText("Login Page")).toBeInTheDocument();
		expect(screen.queryByText("Dashboard")).not.toBeInTheDocument();
	});

	it("redirects authenticated user from /login to /", () => {
		const authContext: AuthContextType = {
			state: {
				status: "authenticated",
				authType: AuthType.BASIC,
				user: authenticatedUser,
				ability: buildAbility([]),
				capabilities: allCapabilitiesEnabled,
			},
			logout: vi.fn(),
		};
		render(
			<TestProviders initialEntries={["/login"]} authContext={authContext}>
				<TestApp />
			</TestProviders>,
		);
		expect(screen.getByText("Dashboard")).toBeInTheDocument();
		expect(screen.queryByText("Login Page")).not.toBeInTheDocument();
	});

	it("redirects authenticated user with passwordChangeRequired to /change-password", () => {
		const userWithPasswordChange = create(MeResponseSchema, {
			...authenticatedUser,
			passwordChangeRequired: true,
		});
		const authContext: AuthContextType = {
			state: {
				status: "authenticated",
				authType: AuthType.BASIC,
				user: userWithPasswordChange,
				ability: buildAbility([]),
				capabilities: allCapabilitiesEnabled,
			},
			logout: vi.fn(),
		};
		render(
			<TestProviders initialEntries={["/"]} authContext={authContext}>
				<TestApp />
			</TestProviders>,
		);
		expect(screen.getByText("Change Password Page")).toBeInTheDocument();
		expect(screen.queryByText("Dashboard")).not.toBeInTheDocument();
	});

	it("allows authenticated user to access protected routes", () => {
		const authContext: AuthContextType = {
			state: {
				status: "authenticated",
				authType: AuthType.BASIC,
				user: authenticatedUser,
				ability: buildAbility([]),
				capabilities: allCapabilitiesEnabled,
			},
			logout: vi.fn(),
		};
		render(
			<TestProviders initialEntries={["/"]} authContext={authContext}>
				<TestApp />
			</TestProviders>,
		);
		expect(screen.getByText("Dashboard")).toBeInTheDocument();
	});

	it("redirects authenticated user with passwordChangeRequired from /login to /change-password", () => {
		const userWithPasswordChange = create(MeResponseSchema, {
			...authenticatedUser,
			passwordChangeRequired: true,
		});
		const authContext: AuthContextType = {
			state: {
				status: "authenticated",
				authType: AuthType.BASIC,
				user: userWithPasswordChange,
				ability: buildAbility([]),
				capabilities: allCapabilitiesEnabled,
			},
			logout: vi.fn(),
		};
		render(
			<TestProviders initialEntries={["/login"]} authContext={authContext}>
				<TestApp />
			</TestProviders>,
		);
		expect(screen.getByText("Change Password Page")).toBeInTheDocument();
		expect(screen.queryByText("Login Page")).not.toBeInTheDocument();
	});

	it("allows anonymous access to /auth/callback", () => {
		const authContext: AuthContextType = {
			state: { status: "anonymous", authType: AuthType.OIDC },
			logout: vi.fn(),
		};
		render(
			<TestProviders
				initialEntries={["/auth/callback"]}
				authContext={authContext}
			>
				<TestApp />
			</TestProviders>,
		);
		expect(screen.getByText("Callback Page")).toBeInTheDocument();
	});

	it("redirects from /tokens to / when etcdTokenAuthEnabled is false", () => {
		const authContext: AuthContextType = {
			state: {
				status: "authenticated",
				authType: AuthType.BASIC,
				user: authenticatedUser,
				ability: buildAbility([{ object: 5, action: 1, domain: "*" } as any]), // TOKEN READ
				capabilities: create(GetCapabilitiesResponseSchema, {
					etcdTokenAuthEnabled: false,
					userManagementEnabled: true,
				}),
			},
			logout: vi.fn(),
		};
		render(
			<TestProviders initialEntries={["/tokens"]} authContext={authContext}>
				<TestApp />
			</TestProviders>,
		);
		expect(screen.getByText("Dashboard")).toBeInTheDocument();
	});

	it("redirects from /webhooks to / when ability lacks Webhook:Read", () => {
		const authContext: AuthContextType = {
			state: {
				status: "authenticated",
				authType: AuthType.BASIC,
				user: authenticatedUser,
				ability: buildAbility([]),
				capabilities: allCapabilitiesEnabled,
			},
			logout: vi.fn(),
		};
		render(
			<TestProviders initialEntries={["/webhooks"]} authContext={authContext}>
				<TestApp />
			</TestProviders>,
		);
		expect(screen.getByText("Dashboard")).toBeInTheDocument();
		expect(screen.queryByText("Webhooks Page")).not.toBeInTheDocument();
	});

	it("allows /webhooks when ability grants Webhook:Read", () => {
		const authContext: AuthContextType = {
			state: {
				status: "authenticated",
				authType: AuthType.BASIC,
				user: authenticatedUser,
				ability: buildAbility([{ object: 6, action: 1, domain: "*" } as any]), // WEBHOOK READ
				capabilities: allCapabilitiesEnabled,
			},
			logout: vi.fn(),
		};
		render(
			<TestProviders initialEntries={["/webhooks"]} authContext={authContext}>
				<TestApp />
			</TestProviders>,
		);
		expect(screen.getByText("Webhooks Page")).toBeInTheDocument();
	});

	it.each(["/config/ns/path", "/config-new/ns/dir", "/config-edit/ns/path"])(
		"redirects from %s to / when ability lacks Namespace:Read",
		(url) => {
			const authContext: AuthContextType = {
				state: {
					status: "authenticated",
					authType: AuthType.BASIC,
					user: authenticatedUser,
					ability: buildAbility([]),
					capabilities: allCapabilitiesEnabled,
				},
				logout: vi.fn(),
			};
			render(
				<TestProviders initialEntries={[url]} authContext={authContext}>
					<TestApp />
				</TestProviders>,
			);
			expect(screen.getByText("Dashboard")).toBeInTheDocument();
			expect(screen.queryByText("Config Page")).not.toBeInTheDocument();
		},
	);

	it("allows /config/... when ability grants Namespace:Read", () => {
		const authContext: AuthContextType = {
			state: {
				status: "authenticated",
				authType: AuthType.BASIC,
				user: authenticatedUser,
				ability: buildAbility([{ object: 1, action: 1, domain: "*" } as any]), // NAMESPACE READ
				capabilities: allCapabilitiesEnabled,
			},
			logout: vi.fn(),
		};
		render(
			<TestProviders
				initialEntries={["/config/ns/path"]}
				authContext={authContext}
			>
				<TestApp />
			</TestProviders>,
		);
		expect(screen.getByText("Config Page")).toBeInTheDocument();
	});

	it("redirects from /users to / when userManagementEnabled is false", () => {
		const authContext: AuthContextType = {
			state: {
				status: "authenticated",
				authType: AuthType.BASIC,
				user: authenticatedUser,
				ability: buildAbility([{ object: 3, action: 1, domain: "*" } as any]), // USER READ
				capabilities: create(GetCapabilitiesResponseSchema, {
					etcdTokenAuthEnabled: true,
					userManagementEnabled: false,
				}),
			},
			logout: vi.fn(),
		};
		render(
			<TestProviders initialEntries={["/users"]} authContext={authContext}>
				<TestApp />
			</TestProviders>,
		);
		expect(screen.getByText("Dashboard")).toBeInTheDocument();
	});

	it("redirects from /users to / when authType is NONE, even with userManagementEnabled true and User:Read", () => {
		// Passthrough mode (ui.auth.enabled=true, ui.auth.type=none): capabilities
		// are enabled/RBAC grants read, but there's no real identity provider —
		// CreateUser is rejected backend-side (internal/handler/v2/user/handler.go).
		const authContext: AuthContextType = {
			state: {
				status: "authenticated",
				authType: AuthType.NONE,
				user: authenticatedUser,
				ability: buildAbility([{ object: 3, action: 1, domain: "*" } as any]), // USER READ
				capabilities: allCapabilitiesEnabled,
			},
			logout: vi.fn(),
		};
		render(
			<TestProviders initialEntries={["/users"]} authContext={authContext}>
				<TestApp />
			</TestProviders>,
		);
		expect(screen.getByText("Dashboard")).toBeInTheDocument();
	});

	it("allows /users when authType is a real provider, userManagementEnabled true, and User:Read", () => {
		const authContext: AuthContextType = {
			state: {
				status: "authenticated",
				authType: AuthType.BASIC,
				user: authenticatedUser,
				ability: buildAbility([{ object: 3, action: 1, domain: "*" } as any]), // USER READ
				capabilities: allCapabilitiesEnabled,
			},
			logout: vi.fn(),
		};
		render(
			<TestProviders initialEntries={["/users"]} authContext={authContext}>
				<Routes>
					<Route element={<AuthGuard />}>
						<Route path="/" element={<div>Dashboard</div>} />
						<Route path="/users" element={<div>Users Page</div>} />
					</Route>
				</Routes>
			</TestProviders>,
		);
		expect(screen.getByText("Users Page")).toBeInTheDocument();
	});

	describe("return-to", () => {
		const cliPath =
			"/auth/cli?challenge=abc&state=xyz&redirect_uri=http%3A%2F%2F127.0.0.1%3A5000%2Fcallback";

		it("sends an anonymous user to /login with the full path as next", () => {
			renderAt(cliPath, {
				state: { status: "anonymous", authType: AuthType.BASIC },
				logout: vi.fn(),
			});
			expect(screen.getByText("Login Page")).toBeInTheDocument();
			const search = screen.getByRole("status", { name: "location" });
			expect(
				new URLSearchParams(search.textContent?.split("?")[1]).get("next"),
			).toBe(cliPath);
		});

		it("does not add next for the root path", () => {
			renderAt("/", {
				state: { status: "anonymous", authType: AuthType.BASIC },
				logout: vi.fn(),
			});
			expect(
				screen.getByRole("status", { name: "location" }),
			).toHaveTextContent(/^\/login$/);
		});

		it("returns a signed-in user from /login to a safe next path", () => {
			renderAt(`/login?next=${encodeURIComponent(cliPath)}`, authed());
			expect(screen.getByText("CLI Page")).toBeInTheDocument();
			expect(
				screen.getByRole("status", { name: "location" }),
			).toHaveTextContent(cliPath);
		});

		it.each([["//evil.com"], ["/\\evil.com"], ["https://evil.com/"]])(
			"ignores the unsafe next %s and lands on /",
			(next) => {
				renderAt(`/login?next=${encodeURIComponent(next)}`, authed());
				expect(screen.getByText("Dashboard")).toBeInTheDocument();
			},
		);

		it("carries next through the forced password change", () => {
			renderAt(cliPath, authed(true));
			expect(screen.getByText("Change Password Page")).toBeInTheDocument();
			const location = screen.getByRole("status", { name: "location" });
			expect(
				new URLSearchParams(location.textContent?.split("?")[1]).get("next"),
			).toBe(cliPath);
		});

		it("keeps next when /login forwards to the forced password change", () => {
			renderAt(`/login?next=${encodeURIComponent(cliPath)}`, authed(true));
			const location = screen.getByRole("status", { name: "location" });
			expect(location.textContent?.startsWith("/change-password?")).toBe(true);
			expect(
				new URLSearchParams(location.textContent?.split("?")[1]).get("next"),
			).toBe(cliPath);
		});

		it("returns to next once the password has been changed", () => {
			renderAt(
				`/change-password?next=${encodeURIComponent(cliPath)}`,
				authed(),
			);
			expect(screen.getByText("CLI Page")).toBeInTheDocument();
		});
	});
});
