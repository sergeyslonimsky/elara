import { Navigate, Outlet, useLocation, useSearchParams } from "react-router";
import { uiVisibility } from "@/auth/uiVisibility";
import { useAuth } from "@/components/auth-provider";
import { FullScreenError } from "@/components/full-screen-error";
import { FullScreenLoader } from "@/components/full-screen-loader";
import { NEXT_PARAM, safeReturnPath, withNext } from "@/lib/return-to";

const PUBLIC_PATHS = ["/login", "/auth/callback"];

// Pages of the login flow itself: never a destination to return to.
const AUTH_PAGES = [...PUBLIC_PATHS, "/change-password"];

export function AuthGuard() {
	const { state } = useAuth();
	const { pathname, search } = useLocation();
	const [searchParams] = useSearchParams();

	if (state.status === "loading") {
		return <FullScreenLoader />;
	}

	if (state.status === "error") {
		return (
			<FullScreenError
				message={state.error.message || "Failed to connect to server"}
			/>
		);
	}

	if (state.status === "anonymous") {
		if (PUBLIC_PATHS.includes(pathname)) {
			return <Outlet />;
		}
		// Remember where the user was going, so login can bring them back.
		return <Navigate to={withNext("/login", pathname + search)} replace />;
	}

	// authenticated
	const visibility = uiVisibility(
		state.ability,
		state.capabilities,
		state.authType,
	);

	// Route protection based on visibility
	if (pathname.startsWith("/users") && !visibility.canSeeUsersSection) {
		return <Navigate to="/" replace />;
	}
	if (pathname.startsWith("/groups") && !visibility.canSeeGroupsSection) {
		return <Navigate to="/" replace />;
	}
	if (pathname.startsWith("/clients") && !visibility.canSeeClientsSection) {
		return <Navigate to="/" replace />;
	}
	if (pathname.startsWith("/tokens") && !visibility.canSeeTokensSection) {
		return <Navigate to="/" replace />;
	}
	if (
		pathname.startsWith("/namespaces") &&
		!visibility.canSeeNamespacesSection
	) {
		return <Navigate to="/" replace />;
	}
	if (pathname.startsWith("/browse") && !visibility.canSeeConfigsSection) {
		return <Navigate to="/" replace />;
	}
	if (pathname.startsWith("/config") && !visibility.canSeeConfigsSection) {
		return <Navigate to="/" replace />;
	}
	if (pathname.startsWith("/webhooks") && !visibility.canSeeWebhooksSection) {
		return <Navigate to="/" replace />;
	}

	// The return-to path carried by /login and /change-password.
	const requestedNext = safeReturnPath(searchParams.get(NEXT_PARAM));

	if (state.user.passwordChangeRequired && pathname !== "/change-password") {
		const returnTo = AUTH_PAGES.includes(pathname)
			? requestedNext
			: pathname + search;
		return <Navigate to={withNext("/change-password", returnTo)} replace />;
	}

	// Not passwordChangeRequired: redirect away from auth pages, back to
	// where the user was going.
	if (
		!state.user.passwordChangeRequired &&
		(pathname === "/login" || pathname === "/change-password")
	) {
		return <Navigate to={requestedNext ?? "/"} replace />;
	}

	// passwordChangeRequired + pathname === "/change-password": allow through
	return <Outlet />;
}
