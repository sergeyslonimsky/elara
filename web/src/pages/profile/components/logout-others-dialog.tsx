import { useMutation } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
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
import { revokeMyOtherSessions } from "@/gen/elara/session/v1/session_service-SessionService_connectquery";
import { invalidateAllSessions } from "@/lib/queries";
import { toastError } from "@/lib/toast";

interface LogoutOthersDialogProps {
	/** Disable the trigger when there is nothing else to sign out. */
	readonly disabled?: boolean;
}

function revokedMessage(count: number): string {
	if (count === 0) return "No other sessions to sign out";
	return count === 1
		? "Signed out of 1 other session"
		: `Signed out of ${count} other sessions`;
}

/** "Log out everywhere else": revokes every session but the current one. */
export function LogoutOthersDialog({ disabled }: LogoutOthersDialogProps) {
	const queryClient = useQueryClient();
	const mutation = useMutation(revokeMyOtherSessions, {
		onSuccess: (res) => {
			toast.success(revokedMessage(res.revokedCount));
			invalidateAllSessions(queryClient);
		},
		onError: toastError,
	});

	return (
		<AlertDialog>
			<AlertDialogTrigger
				render={<Button variant="outline" size="sm" disabled={disabled} />}
			>
				Log out everywhere else
			</AlertDialogTrigger>
			<AlertDialogContent>
				<AlertDialogHeader>
					<AlertDialogTitle>Log out everywhere else?</AlertDialogTitle>
					<AlertDialogDescription>
						Every other browser and CLI signed in as you will be signed out.
						This session stays signed in.
					</AlertDialogDescription>
				</AlertDialogHeader>
				<AlertDialogFooter>
					<AlertDialogCancel>Cancel</AlertDialogCancel>
					<AlertDialogAction
						className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
						disabled={mutation.isPending}
						onClick={() => mutation.mutate({})}
					>
						{mutation.isPending ? "Signing out..." : "Log out others"}
					</AlertDialogAction>
				</AlertDialogFooter>
			</AlertDialogContent>
		</AlertDialog>
	);
}
