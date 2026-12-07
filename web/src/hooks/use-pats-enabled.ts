import { useAuth } from "@/components/auth-provider";
import { AuthType } from "@/gen/elara/auth/v1/auth_pb";
import type { GetCapabilitiesResponse } from "@/gen/elara/capabilities/v1/capabilities_service_pb";

/**
 * Personal access tokens need both etcd client auth (a PAT is presented on the
 * etcd port) and UI auth (a PAT belongs to a user); the server mounts
 * PATService only when both are on. Passthrough auth (AuthType.NONE) has no
 * real user to own a PAT, so it is excluded too — fail closed while the auth
 * type is unknown.
 */
export function patsEnabled(
	capabilities: GetCapabilitiesResponse,
	authType: AuthType | undefined,
): boolean {
	const hasRealAuthProvider =
		authType !== undefined &&
		authType !== AuthType.NONE &&
		authType !== AuthType.UNSPECIFIED;
	return (
		capabilities.etcdTokenAuthEnabled &&
		capabilities.userManagementEnabled &&
		hasRealAuthProvider
	);
}

/** Whether the personal access token UI should be shown for the caller. */
export function usePATsEnabled(): boolean {
	const { state } = useAuth();
	if (state.status !== "authenticated") return false;
	return patsEnabled(state.capabilities, state.authType);
}
