import { useMutation } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { Trash2 } from "lucide-react";
import { useCallback } from "react";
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
import {
	revokeMyPAT,
	revokeUserPAT,
} from "@/gen/elara/pat/v1/pat_service-PATService_connectquery";
import { invalidate } from "@/lib/queries";
import { toastError } from "@/lib/toast";

interface RevokePATDialogProps {
	readonly patId: string;
	readonly patName: string;
	/**
	 * Owner of the PAT when an admin revokes another user's token. Omit to
	 * revoke one of the caller's own PATs.
	 */
	readonly userId?: string;
}

export function RevokePATDialog({
	patId,
	patName,
	userId,
}: RevokePATDialogProps) {
	const queryClient = useQueryClient();

	const onSuccess = useCallback(() => {
		toast.success(`Personal access token "${patName}" revoked`);
		invalidate(queryClient, userId ? "userPats" : "myPats");
	}, [patName, queryClient, userId]);

	const revokeMine = useMutation(revokeMyPAT, {
		onSuccess,
		onError: toastError,
	});
	const revokeUsers = useMutation(revokeUserPAT, {
		onSuccess,
		onError: toastError,
	});
	const isPending = revokeMine.isPending || revokeUsers.isPending;

	const handleRevoke = () => {
		if (userId) {
			revokeUsers.mutate({ userId, id: patId });
		} else {
			revokeMine.mutate({ id: patId });
		}
	};

	return (
		<AlertDialog>
			<AlertDialogTrigger
				render={
					<Button
						variant="ghost"
						size="icon-xs"
						title="Revoke personal access token"
					/>
				}
			>
				<Trash2 className="h-3.5 w-3.5 text-destructive" />
				<span className="sr-only">Revoke {patName}</span>
			</AlertDialogTrigger>
			<AlertDialogContent>
				<AlertDialogHeader>
					<AlertDialogTitle>Revoke personal access token?</AlertDialogTitle>
					<AlertDialogDescription>
						This will immediately revoke{" "}
						<span className="font-medium">{patName}</span>. etcdctl and scripts
						using it will stop working. This action cannot be undone.
					</AlertDialogDescription>
				</AlertDialogHeader>
				<AlertDialogFooter>
					<AlertDialogCancel>Cancel</AlertDialogCancel>
					<AlertDialogAction
						className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
						disabled={isPending}
						onClick={handleRevoke}
					>
						{isPending ? "Revoking..." : "Revoke"}
					</AlertDialogAction>
				</AlertDialogFooter>
			</AlertDialogContent>
		</AlertDialog>
	);
}
