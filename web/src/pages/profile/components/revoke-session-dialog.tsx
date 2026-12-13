import { useMutation } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { LogOut } from "lucide-react";
import { useCallback } from "react";
import { useNavigate } from "react-router";
import { toast } from "sonner";
import { useAuth } from "@/components/auth-provider";
import {
	AlertDialog,
	AlertDialogAction,
	AlertDialogCancel,
	AlertDialogContent,
	AlertDialogDescription,
	AlertDialogFooter,
	AlertDialogHeader,
	AlertDialogTitle,
	AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import type { Session } from "@/gen/elara/session/v1/session_pb";
import { revokeMySession } from "@/gen/elara/session/v1/session_service-SessionService_connectquery";
import { invalidateAllSessions } from "@/lib/queries";
import { toastError } from "@/lib/toast";

interface RevokeSessionDialogProps {
	readonly session: Session;
}

/**
 * Revokes one of the caller's own sessions. Revoking the current session is a
 * logout: the server does not clear the cookie, so the next request would get
 * 401 — run the regular logout flow and go to the login page instead.
 */
export function RevokeSessionDialog({ session }: RevokeSessionDialogProps) {
	const queryClient = useQueryClient();
	const { logout } = useAuth();
	const navigate = useNavigate();
	const isCurrent = session.current;

	const onSuccess = useCallback(async () => {
		if (isCurrent) {
			try {
				await logout();
			} catch {
				// The session is already gone server-side; the logout RPC may
				// fail with 401 — the local auth state is cleared regardless.
			}
			void navigate("/login", { replace: true });
			return;
		}
		toast.success("Session revoked");
		invalidateAllSessions(queryClient);
	}, [isCurrent, logout, navigate, queryClient]);

	const mutation = useMutation(revokeMySession, {
		onSuccess,
		onError: toastError,
	});

	const label = isCurrent ? "Sign out this session" : "Revoke session";

	return (
		<AlertDialog>
			<AlertDialogTrigger
				render={<Button variant="ghost" size="icon-xs" title={label} />}
			>
				<LogOut className="h-3.5 w-3.5 text-destructive" />
				<span className="sr-only">{label}</span>
			</AlertDialogTrigger>
			<AlertDialogContent>
				<AlertDialogHeader>
					<AlertDialogTitle>
						{isCurrent ? "Sign out of this session?" : "Revoke session?"}
					</AlertDialogTitle>
					<AlertDialogDescription>
						{isCurrent
							? "This is the session you are using right now. Revoking it signs you out of this browser."
							: "The device or CLI using this session will be signed out immediately."}
					</AlertDialogDescription>
				</AlertDialogHeader>
				<AlertDialogFooter>
					<AlertDialogCancel>Cancel</AlertDialogCancel>
					<AlertDialogAction
						className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
						disabled={mutation.isPending}
						onClick={() => mutation.mutate({ handle: session.handle })}
					>
						{mutation.isPending ? "Revoking..." : "Revoke"}
					</AlertDialogAction>
				</AlertDialogFooter>
			</AlertDialogContent>
		</AlertDialog>
	);
}
