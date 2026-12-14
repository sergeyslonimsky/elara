import type { MessageInitShape } from "@bufbuild/protobuf";
import { timestampDate, timestampFromDate } from "@bufbuild/protobuf/wkt";
import { useQuery } from "@connectrpc/connect-query";
import { addDays, format, isValid, parse } from "date-fns";
import { ScrollText } from "lucide-react";
import { useId, useMemo, useState } from "react";
import { Link } from "react-router";
import { DataTable } from "@/components/data-table";
import { DatePicker } from "@/components/date-picker";
import { ErrorCard } from "@/components/error-card";
import { UserFilter } from "@/components/filters";
import { PaginationControls } from "@/components/pagination-controls";
import { SkeletonList } from "@/components/skeleton-list";
import { Badge } from "@/components/ui/badge";
import {
	Empty,
	EmptyDescription,
	EmptyHeader,
	EmptyMedia,
	EmptyTitle,
} from "@/components/ui/empty";
import { Label } from "@/components/ui/label";
import {
	Select,
	SelectContent,
	SelectItem,
	SelectTrigger,
	SelectValue,
} from "@/components/ui/select";
import {
	type SessionEvent,
	SessionEventType,
} from "@/gen/elara/session/v1/session_pb";
import { listSessionEvents } from "@/gen/elara/session/v1/session_service-SessionService_connectquery";
import type { ListSessionEventsRequestSchema } from "@/gen/elara/session/v1/session_service_pb";
import { useTableState } from "@/hooks/use-table-state";
import type { AppColumnDef } from "@/lib/table";
import { cn } from "@/lib/utils";

type BadgeVariant = NonNullable<React.ComponentProps<typeof Badge>["variant"]>;

const EVENT_META = {
	[SessionEventType.UNSPECIFIED]: { label: "Unknown", variant: "outline" },
	[SessionEventType.CREATED]: { label: "Created", variant: "success" },
	[SessionEventType.REFRESHED]: { label: "Refreshed", variant: "info" },
	[SessionEventType.REVOKED_BY_USER]: {
		label: "Revoked by user",
		variant: "warning",
	},
	[SessionEventType.REVOKED_BY_ADMIN]: {
		label: "Revoked by admin",
		variant: "destructive-soft",
	},
	[SessionEventType.REVOKED_CASCADE]: {
		label: "Revoked (cascade)",
		variant: "warning-soft",
	},
} satisfies Record<SessionEventType, { label: string; variant: BadgeVariant }>;

/** Event types offered by the filter, in lifecycle order. */
const FILTER_TYPES = [
	SessionEventType.CREATED,
	SessionEventType.REFRESHED,
	SessionEventType.REVOKED_BY_USER,
	SessionEventType.REVOKED_BY_ADMIN,
	SessionEventType.REVOKED_CASCADE,
] as const;

const ALL_TYPES = String(SessionEventType.UNSPECIFIED);

function typeFromValue(value: string): SessionEventType {
	return (
		FILTER_TYPES.find((t) => String(t) === value) ??
		SessionEventType.UNSPECIFIED
	);
}

export function SessionEventTypeBadge({
	type,
}: Readonly<{ type: SessionEventType }>) {
	const meta = EVENT_META[type] ?? EVENT_META[SessionEventType.UNSPECIFIED];
	return <Badge variant={meta.variant}>{meta.label}</Badge>;
}

export interface SessionEventFilters {
	/** User id; empty means every user (global view). */
	readonly userId: string;
	readonly type: SessionEventType;
	/** Inclusive start day, `yyyy-MM-dd` (local time); empty for none. */
	readonly fromDay: string;
	/** Inclusive end day, `yyyy-MM-dd` (local time); empty for none. */
	readonly toDay: string;
}

function parseDay(day: string): Date | undefined {
	if (!day) return undefined;
	const date = parse(day, "yyyy-MM-dd", new Date());
	return isValid(date) ? date : undefined;
}

/**
 * Maps the UI filters onto ListSessionEventsRequest. The date pickers select
 * whole local days, both ends inclusive; the API's `to` is exclusive, so it
 * becomes the start of the day after the picked end day.
 */
export function buildSessionEventsRequest(
	filters: SessionEventFilters,
	pagination: { limit: number; offset: number },
): MessageInitShape<typeof ListSessionEventsRequestSchema> {
	const from = parseDay(filters.fromDay);
	const to = parseDay(filters.toDay);
	return {
		userId: filters.userId,
		type: filters.type,
		from: from ? timestampFromDate(from) : undefined,
		to: to ? timestampFromDate(addDays(to, 1)) : undefined,
		pagination,
	};
}

function buildColumns(showUser: boolean): AppColumnDef<SessionEvent>[] {
	const columns: AppColumnDef<SessionEvent>[] = [
		{
			accessorKey: "timestamp",
			header: "Time",
			cell: ({ row }) => (
				<span className="whitespace-nowrap text-muted-foreground text-sm">
					{row.original.timestamp
						? format(timestampDate(row.original.timestamp), "PP p")
						: "-"}
				</span>
			),
		},
		{
			accessorKey: "type",
			header: "Event",
			cell: ({ row }) => <SessionEventTypeBadge type={row.original.type} />,
		},
	];
	if (showUser) {
		columns.push({
			accessorKey: "userId",
			header: "User",
			cell: ({ row }) => (
				<Link
					to={`/users/${row.original.userId}`}
					className="font-mono text-xs underline-offset-4 hover:underline"
				>
					{row.original.userId}
				</Link>
			),
		});
	}
	columns.push(
		{
			accessorKey: "sessionHandle",
			header: "Session",
			cell: ({ row }) => (
				<span className="font-mono text-muted-foreground text-xs">
					{row.original.sessionHandle || "-"}
				</span>
			),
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
			accessorKey: "reason",
			header: "Details",
			cell: ({ row }) => (
				<span
					className="block max-w-xs truncate text-muted-foreground text-sm"
					title={row.original.userAgent}
				>
					{row.original.reason || row.original.userAgent || "-"}
				</span>
			),
		},
	);
	return columns;
}

interface SessionEventsTableProps {
	/** Pin the log to one user (user page); omit for the global audit view. */
	readonly userId?: string;
	readonly className?: string;
}

/**
 * The session audit log: newest first, filtered by user, event type and a
 * date range, paginated on the server.
 */
export function SessionEventsTable({
	userId,
	className,
}: SessionEventsTableProps) {
	const ids = { type: useId(), from: useId(), to: useId() };
	const { offset, pageSize, setOffset, setPageSize, paginationParams } =
		useTableState();
	const [selectedUser, setSelectedUser] = useState<string[]>([]);
	const [type, setType] = useState<SessionEventType>(
		SessionEventType.UNSPECIFIED,
	);
	const [fromDay, setFromDay] = useState("");
	const [toDay, setToDay] = useState("");

	const request = buildSessionEventsRequest(
		{ userId: userId ?? selectedUser[0] ?? "", type, fromDay, toDay },
		paginationParams,
	);
	const { data, isLoading, error } = useQuery(listSessionEvents, request);

	const columns = useMemo(() => buildColumns(!userId), [userId]);
	const events = data?.events ?? [];

	// Every filter change starts over from the first page.
	const withReset =
		<T,>(set: (value: T) => void) =>
		(value: T) => {
			set(value);
			setOffset(0);
		};

	return (
		<div className={cn("flex flex-col gap-3", className)}>
			<fieldset className="flex flex-wrap items-end gap-3">
				<legend className="sr-only">Filters</legend>
				{!userId && (
					<div className="flex w-56 flex-col gap-1.5">
						<span className="font-medium text-sm">User</span>
						<UserFilter
							multiple={false}
							value={selectedUser}
							onValueChange={withReset(setSelectedUser)}
						/>
					</div>
				)}
				<div className="flex flex-col gap-1.5">
					<Label htmlFor={ids.type}>Event type</Label>
					<Select
						value={String(type)}
						onValueChange={(v) => {
							if (v === null) return;
							withReset(setType)(typeFromValue(v));
						}}
					>
						<SelectTrigger id={ids.type} className="w-48">
							<SelectValue>
								{(v: string) =>
									v === ALL_TYPES
										? "All events"
										: EVENT_META[typeFromValue(v)].label
								}
							</SelectValue>
						</SelectTrigger>
						<SelectContent>
							<SelectItem value={ALL_TYPES}>All events</SelectItem>
							{FILTER_TYPES.map((t) => (
								<SelectItem key={t} value={String(t)}>
									{EVENT_META[t].label}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
				</div>
				<div className="flex flex-col gap-1.5">
					<Label htmlFor={ids.from}>From</Label>
					<DatePicker
						id={ids.from}
						className="w-44"
						value={fromDay}
						max={toDay || undefined}
						placeholder="Any day"
						clearable
						clearLabel="Clear from date"
						onChange={withReset(setFromDay)}
					/>
				</div>
				<div className="flex flex-col gap-1.5">
					<Label htmlFor={ids.to}>To</Label>
					<DatePicker
						id={ids.to}
						className="w-44"
						value={toDay}
						min={fromDay || undefined}
						placeholder="Any day"
						clearable
						clearLabel="Clear to date"
						onChange={withReset(setToDay)}
					/>
				</div>
			</fieldset>

			{error && <ErrorCard message={error.message} />}
			{isLoading ? (
				<SkeletonList count={4} className="h-10" />
			) : (
				!error &&
				(events.length === 0 ? (
					<Empty className="border py-10">
						<EmptyHeader>
							<EmptyMedia variant="icon">
								<ScrollText />
							</EmptyMedia>
							<EmptyTitle>No session events</EmptyTitle>
							<EmptyDescription>
								Nothing matches these filters.
							</EmptyDescription>
						</EmptyHeader>
					</Empty>
				) : (
					<DataTable columns={columns} data={events} nameColumnWidth="w-48" />
				))
			)}

			<PaginationControls
				total={data?.pagination?.total ?? 0}
				pageSize={pageSize}
				offset={offset}
				onOffsetChange={setOffset}
				onPageSizeChange={setPageSize}
			/>
		</div>
	);
}
