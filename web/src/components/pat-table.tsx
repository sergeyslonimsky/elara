import { timestampDate } from "@bufbuild/protobuf/wkt";
import { format } from "date-fns";
import { KeyRound } from "lucide-react";
import { useMemo } from "react";
import { DataTable } from "@/components/data-table";
import { RevokePATDialog } from "@/components/revoke-pat-dialog";
import { Badge } from "@/components/ui/badge";
import {
	Empty,
	EmptyDescription,
	EmptyHeader,
	EmptyMedia,
	EmptyTitle,
} from "@/components/ui/empty";
import type { PersonalAccessToken } from "@/gen/elara/pat/v1/pat_pb";
import { useNow } from "@/hooks/use-now";
import type { AppColumnDef } from "@/lib/table";
import { timeAgo } from "@/lib/time";

interface PATTableProps {
	readonly pats: PersonalAccessToken[];
	/** Owner of the listed PATs for the admin view; omit for the caller's own. */
	readonly userId?: string;
	readonly emptyDescription: string;
	readonly className?: string;
}

function ScopeBadges({ pat }: Readonly<{ pat: PersonalAccessToken }>) {
	const namespaces = pat.scope?.namespaces ?? [];
	return (
		<div className="flex flex-wrap gap-1">
			{pat.scope?.readOnly && <Badge variant="outline">read-only</Badge>}
			{namespaces.length === 0 ? (
				<Badge variant="secondary">all namespaces</Badge>
			) : (
				namespaces.map((ns) => (
					<Badge key={ns} variant="secondary" className="font-mono text-xs">
						{ns}
					</Badge>
				))
			)}
		</div>
	);
}

function ExpiresCell({ pat }: Readonly<{ pat: PersonalAccessToken }>) {
	const now = useNow();
	if (!pat.expiresAt) return <span className="text-muted-foreground">-</span>;
	const date = timestampDate(pat.expiresAt);
	const expired = date.getTime() <= now;
	return (
		<span className="flex items-center gap-2 text-muted-foreground text-sm">
			{format(date, "PP")}
			{expired && <Badge variant="destructive">expired</Badge>}
		</span>
	);
}

function lastUsed(pat: PersonalAccessToken): string {
	if (!pat.lastUsedAt) return "Never";
	const ago = timeAgo(timestampDate(pat.lastUsedAt));
	return pat.lastUsedIp ? `${ago} · ${pat.lastUsedIp}` : ago;
}

function buildColumns(userId?: string): AppColumnDef<PersonalAccessToken>[] {
	return [
		{
			accessorKey: "name",
			header: "Name",
			cell: ({ row }) => (
				<div className="flex items-center gap-2">
					<KeyRound className="h-4 w-4 shrink-0 text-muted-foreground" />
					<span className="font-medium text-sm">{row.original.name}</span>
				</div>
			),
		},
		{
			id: "scope",
			header: "Scope",
			cell: ({ row }) => <ScopeBadges pat={row.original} />,
		},
		{
			accessorKey: "createdAt",
			header: "Created",
			cell: ({ row }) => (
				<span className="text-muted-foreground text-sm">
					{row.original.createdAt
						? format(timestampDate(row.original.createdAt), "PP")
						: "-"}
				</span>
			),
		},
		{
			accessorKey: "expiresAt",
			header: "Expires",
			cell: ({ row }) => <ExpiresCell pat={row.original} />,
		},
		{
			accessorKey: "lastUsedAt",
			header: "Last used",
			cell: ({ row }) => (
				<span className="text-muted-foreground text-sm">
					{lastUsed(row.original)}
				</span>
			),
		},
		{
			id: "actions",
			header: () => <span className="sr-only">Actions</span>,
			cell: ({ row }) => (
				<div className="flex justify-end">
					<RevokePATDialog
						patId={row.original.id}
						patName={row.original.name}
						userId={userId}
					/>
				</div>
			),
		},
	];
}

/** Lists personal access tokens with their scope, expiry, last use and revoke. */
export function PATTable({
	pats,
	userId,
	emptyDescription,
	className,
}: PATTableProps) {
	const columns = useMemo(() => buildColumns(userId), [userId]);

	if (pats.length === 0) {
		return (
			<Empty className="border py-10">
				<EmptyHeader>
					<EmptyMedia variant="icon">
						<KeyRound />
					</EmptyMedia>
					<EmptyTitle>No personal access tokens</EmptyTitle>
					<EmptyDescription>{emptyDescription}</EmptyDescription>
				</EmptyHeader>
			</Empty>
		);
	}

	return (
		<DataTable
			columns={columns}
			data={pats}
			nameColumnWidth="w-[25%]"
			className={className}
		/>
	);
}
