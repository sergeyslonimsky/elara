import { useQuery } from "@connectrpc/connect-query";
import { useCallback } from "react";
import { ErrorCard } from "@/components/error-card";
import { SessionTable } from "@/components/session-table";
import { SkeletonList } from "@/components/skeleton-list";
import type { Session } from "@/gen/elara/session/v1/session_pb";
import { listMySessions } from "@/gen/elara/session/v1/session_service-SessionService_connectquery";
import { LogoutOthersDialog } from "./logout-others-dialog";
import { RevokeSessionDialog } from "./revoke-session-dialog";

/** The caller's own active sessions: list, revoke one, log out the others. */
export function SessionsSection() {
	const { data, isLoading, error } = useQuery(listMySessions, {});
	const sessions = data?.sessions ?? [];
	const hasOthers = sessions.some((s) => !s.current);

	const renderAction = useCallback(
		(session: Session) => <RevokeSessionDialog session={session} />,
		[],
	);

	return (
		<section
			aria-labelledby="sessions-heading"
			className="flex flex-col gap-3 rounded-xl border bg-card p-4"
		>
			<div className="flex items-start justify-between gap-4">
				<div className="flex flex-col gap-1">
					<h2 id="sessions-heading" className="font-semibold text-base">
						Sessions
					</h2>
					<p className="max-w-2xl text-muted-foreground text-sm">
						Browsers and CLIs signed in as you. Revoke a session you don't
						recognize; revoking this one signs you out.
					</p>
				</div>
				<LogoutOthersDialog disabled={isLoading || !!error || !hasOthers} />
			</div>

			{error && <ErrorCard message={error.message} />}
			{isLoading ? (
				<SkeletonList count={2} className="h-12" />
			) : (
				!error && (
					<SessionTable
						sessions={sessions}
						renderAction={renderAction}
						emptyDescription="You have no active sessions."
					/>
				)
			)}
		</section>
	);
}
