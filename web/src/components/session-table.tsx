import { timestampDate } from "@bufbuild/protobuf/wkt";
import { format } from "date-fns";
import { Globe, MonitorSmartphone, Terminal } from "lucide-react";
import { type ReactNode, useMemo } from "react";
import { DataTable } from "@/components/data-table";
import { Badge } from "@/components/ui/badge";
import {
	Empty,
	EmptyDescription,
	EmptyHeader,
	EmptyMedia,
	EmptyTitle,
} from "@/components/ui/empty";
import {
	ClientType,
	type Session,
	SessionStatus,
} from "@/gen/elara/session/v1/session_pb";
import type { AppColumnDef } from "@/lib/table";
import { timeAgo } from "@/lib/time";

interface SessionTableProps {
	readonly sessions: Session[];
	/** Show the status column — the admin view lists revoked/expired too. */
	readonly showStatus?: boolean;
	/** Renders the row action (revoke / terminate); omit for none. */
	readonly renderAction?: (session: Session) => ReactNode;
	readonly emptyDescription: string;
	readonly className?: string;
}

const CLIENT_LABEL = {
	[ClientType.UNSPECIFIED]: "Unknown",
	[ClientType.WEB]: "Web",
	[ClientType.CLI]: "CLI",
} satisfies Record<ClientType, string>;

export function SessionStatusBadge({
	status,
}: Readonly<{ status: SessionStatus }>) {
	switch (status) {
		case SessionStatus.ACTIVE:
			return <Badge variant="success">active</Badge>;
		case SessionStatus.REVOKED:
			return <Badge variant="destructive-soft">revoked</Badge>;
		case SessionStatus.EXPIRED:
			return <Badge variant="outline">expired</Badge>;
		default:
			return <Badge variant="outline">unknown</Badge>;
	}
}

function ClientCell({ session }: Readonly<{ session: Session }>) {
	const Icon = session.clientType === ClientType.CLI ? Terminal : Globe;
	return (
		<div className="flex min-w-0 items-start gap-2">
			<Icon
				className="mt-0.5 h-4 w-4 shrink-0 text-muted-foreground"
				aria-hidden
			/>
			<div className="flex min-w-0 flex-col gap-0.5">
				<div className="flex items-center gap-2">
					<span className="font-medium text-sm">
						{CLIENT_LABEL[session.clientType]}
					</span>
					{session.current && <Badge variant="info">This session</Badge>}
				</div>
				{session.userAgent && (
					<span
						className="max-w-xs truncate text-muted-foreground text-xs"
						title={session.userAgent}
					>
						{session.userAgent}
					</span>
				)}
			</div>
		</div>
	);
}

function DateCell({
	ts,
	relative = false,
}: Readonly<{ ts: Session["createdAt"]; relative?: boolean }>) {
	if (!ts) return <span className="text-muted-foreground text-sm">-</span>;
	const date = timestampDate(ts);
	return (
		<span
			className="text-muted-foreground text-sm"
			title={format(date, "PPpp")}
		>
			{relative ? timeAgo(date) : format(date, "PP p")}
		</span>
	);
}

function buildColumns(
	showStatus: boolean,
	renderAction?: (session: Session) => ReactNode,
): AppColumnDef<Session>[] {
	const columns: AppColumnDef<Session>[] = [
		{
			id: "client",
			header: "Client",
			cell: ({ row }) => <ClientCell session={row.original} />,
		},
		{
			accessorKey: "ip",
			header: "IP address",
			cell: ({ row }) => (
				<span className="font-mono text-muted-foreground text-xs">
					{row.original.ip || "-"}
				</span>
			),
		},
		{
			accessorKey: "createdAt",
			header: "Signed in",
			cell: ({ row }) => <DateCell ts={row.original.createdAt} />,
		},
		{
			accessorKey: "lastSeenAt",
			header: "Last seen",
			cell: ({ row }) => <DateCell ts={row.original.lastSeenAt} relative />,
		},
		{
			accessorKey: "expiresAt",
			header: "Expires",
			cell: ({ row }) => <DateCell ts={row.original.expiresAt} />,
		},
	];
	if (showStatus) {
		columns.push({
			accessorKey: "status",
			header: "Status",
			cell: ({ row }) => <SessionStatusBadge status={row.original.status} />,
		});
	}
	if (renderAction) {
		columns.push({
			id: "actions",
			header: () => <span className="sr-only">Actions</span>,
			cell: ({ row }) => (
				<div className="flex justify-end">{renderAction(row.original)}</div>
			),
		});
	}
	return columns;
}

/** Lists sessions with client, origin, timestamps and an optional row action. */
export function SessionTable({
	sessions,
	showStatus = false,
	renderAction,
	emptyDescription,
	className,
}: SessionTableProps) {
	const columns = useMemo(
		() => buildColumns(showStatus, renderAction),
		[showStatus, renderAction],
	);

	if (sessions.length === 0) {
		return (
			<Empty className="border py-10">
				<EmptyHeader>
					<EmptyMedia variant="icon">
						<MonitorSmartphone />
					</EmptyMedia>
					<EmptyTitle>No sessions</EmptyTitle>
					<EmptyDescription>{emptyDescription}</EmptyDescription>
				</EmptyHeader>
			</Empty>
		);
	}

	return (
		<DataTable
			columns={columns}
			data={sessions}
			nameColumnWidth="w-[35%]"
			className={className}
		/>
	);
}
