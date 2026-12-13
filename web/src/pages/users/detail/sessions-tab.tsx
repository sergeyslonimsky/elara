import { Code, ConnectError } from "@connectrpc/connect";
import { useQuery } from "@connectrpc/connect-query";
import { useCallback } from "react";
import { ErrorCard } from "@/components/error-card";
import { SessionEventsTable } from "@/components/session-events-table";
import { SessionTable } from "@/components/session-table";
import { SkeletonList } from "@/components/skeleton-list";
import { type Session, SessionStatus } from "@/gen/elara/session/v1/session_pb";
import { listUserSessions } from "@/gen/elara/session/v1/session_service-SessionService_connectquery";
import { TerminateSessionDialog } from "./terminate-session-dialog";

interface SessionsTabProps {
	readonly userId: string;
}

function isPermissionDenied(error: unknown): boolean {
	return ConnectError.from(error).code === Code.PermissionDenied;
}

/**
 * Admin view of a user's sessions — every session incl. revoked and expired,
 * with terminate on active ones — and that user's session audit log. The
 * caller gates rendering on the ability to manage users; the server also
 * refuses when the target holds rights the caller lacks, which shows as a
 * notice rather than an error.
 */
export function SessionsTab({ userId }: SessionsTabProps) {
	const { data, isLoading, error } = useQuery(
		listUserSessions,
		{ userId },
		{ enabled: !!userId, retry: false },
	);

	const renderAction = useCallback(
		(session: Session) =>
			session.status === SessionStatus.ACTIVE ? (
				<TerminateSessionDialog userId={userId} session={session} />
			) : null,
		[userId],
	);

	if (error && isPermissionDenied(error)) {
		return (
			<p className="rounded-xl border bg-card p-4 text-muted-foreground text-sm">
				You cannot manage this user's sessions: they hold permissions you do not
				have.
			</p>
		);
	}

	return (
		<div className="flex flex-col gap-4">
			<section
				aria-labelledby="user-sessions-heading"
				className="flex flex-col gap-3 rounded-xl border bg-card p-4"
			>
				<div className="flex flex-col gap-1">
					<h2 id="user-sessions-heading" className="font-semibold text-base">
						Sessions
					</h2>
					<p className="text-muted-foreground text-sm">
						Browsers and CLIs this user signed in with, including revoked and
						expired ones. Terminate an active session to sign it out.
					</p>
				</div>
				{error && <ErrorCard message={error.message} />}
				{isLoading ? (
					<SkeletonList count={2} className="h-12" />
				) : (
					!error && (
						<SessionTable
							sessions={data?.sessions ?? []}
							showStatus
							renderAction={renderAction}
							emptyDescription="This user has never signed in."
						/>
					)
				)}
			</section>
			<section
				aria-labelledby="user-session-events-heading"
				className="flex flex-col gap-3 rounded-xl border bg-card p-4"
			>
				<h2
					id="user-session-events-heading"
					className="font-semibold text-base"
				>
					Session activity
				</h2>
				<SessionEventsTable userId={userId} />
			</section>
		</div>
	);
}
