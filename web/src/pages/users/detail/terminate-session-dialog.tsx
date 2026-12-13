import { useMutation } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { LogOut } from "lucide-react";
import { useId, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
	DialogTrigger,
} from "@/components/ui/dialog";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import type { Session } from "@/gen/elara/session/v1/session_pb";
import { terminateSession } from "@/gen/elara/session/v1/session_service-SessionService_connectquery";
import { invalidateAllSessions } from "@/lib/queries";
import { toastError } from "@/lib/toast";

/** Mirrors the server-side max_len on TerminateSessionRequest.reason. */
const REASON_MAX_LENGTH = 512;

interface TerminateSessionDialogProps {
	readonly userId: string;
	readonly session: Session;
}

/** Admin action: end one of another user's active sessions, with a reason. */
export function TerminateSessionDialog({
	userId,
	session,
}: TerminateSessionDialogProps) {
	const queryClient = useQueryClient();
	const reasonId = useId();
	const [open, setOpen] = useState(false);
	const [reason, setReason] = useState("");

	const mutation = useMutation(terminateSession, {
		onSuccess: () => {
			toast.success("Session terminated");
			invalidateAllSessions(queryClient);
			setOpen(false);
			setReason("");
		},
		onError: toastError,
	});

	const handleConfirm = () => {
		mutation.mutate({
			userId,
			handle: session.handle,
			reason: reason.trim(),
		});
	};

	return (
		<Dialog open={open} onOpenChange={setOpen}>
			<DialogTrigger
				render={
					<Button variant="ghost" size="icon-xs" title="Terminate session" />
				}
			>
				<LogOut className="h-3.5 w-3.5 text-destructive" />
				<span className="sr-only">Terminate session</span>
			</DialogTrigger>
			<DialogContent>
				<DialogHeader>
					<DialogTitle>Terminate session?</DialogTitle>
					<DialogDescription>
						The browser or CLI using this session will be signed out
						immediately. The user can sign in again.
					</DialogDescription>
				</DialogHeader>
				<div className="flex flex-col gap-2">
					<Label htmlFor={reasonId}>Reason (optional)</Label>
					<Textarea
						id={reasonId}
						value={reason}
						maxLength={REASON_MAX_LENGTH}
						placeholder="terminated by admin"
						onChange={(e) => setReason(e.target.value)}
					/>
					<p className="text-muted-foreground text-xs">
						Recorded in the session audit log.
					</p>
				</div>
				<DialogFooter>
					<Button
						variant="outline"
						onClick={() => setOpen(false)}
						disabled={mutation.isPending}
					>
						Cancel
					</Button>
					<Button
						variant="destructive"
						onClick={handleConfirm}
						disabled={mutation.isPending}
					>
						{mutation.isPending ? "Terminating..." : "Terminate"}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
