import { useQuery } from "@connectrpc/connect-query";
import { useState } from "react";
import { useNavigate } from "react-router";
import { useAbility } from "@/auth/ability-context";
import { ErrorCard } from "@/components/error-card";
import { PageShell } from "@/components/page-shell";
import { PaginationControls } from "@/components/pagination-controls";
import { SearchInput } from "@/components/search-input";
import { SessionEventsTable } from "@/components/session-events-table";
import { SkeletonList } from "@/components/skeleton-list";
import { Checkbox } from "@/components/ui/checkbox";
import { Label } from "@/components/ui/label";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { listUsers } from "@/gen/elara/user/v1/user_service-UserService_connectquery";
import { useTableState } from "@/hooks/use-table-state";
import { CreateUserDialog } from "./components/create-user-dialog";
import { UserTable } from "./components/user-table";

type UsersTab = "users" | "audit";

export function UsersPage() {
	const navigate = useNavigate();
	// The global session audit log needs User:write on every user ("*") on the
	// server — the same grant that lets an admin manage users at all.
	const canSeeAudit = useAbility().can("write", "User");
	const [tab, setTab] = useState<UsersTab>("users");
	const [showDeactivated, setShowDeactivated] = useState(false);
	const {
		offset,
		pageSize,
		searchInput,
		query,
		setOffset,
		setPageSize,
		setSearchInput,
		handleSearch,
		handleClear,
	} = useTableState();

	const { data, isLoading, error, refetch, isFetching } = useQuery(listUsers, {
		pagination: { limit: pageSize, offset },
		search: query,
	});

	const usersList = (
		<div className="flex flex-col gap-4">
			{error && <ErrorCard message={error.message} />}

			<div className="flex items-center gap-2">
				<Checkbox
					id="show-deactivated"
					checked={showDeactivated}
					onCheckedChange={(checked) => setShowDeactivated(checked)}
				/>
				<Label htmlFor="show-deactivated" className="cursor-pointer">
					Show deactivated
				</Label>
			</div>

			{isLoading ? (
				<SkeletonList count={5} className="h-16" />
			) : (
				<UserTable
					users={data?.users ?? []}
					isLoading={isLoading}
					query={query}
					showDeactivated={showDeactivated}
					onRowClick={(user) => {
						void navigate(`/users/${user.id}`);
					}}
				/>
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

	return (
		<PageShell
			title="Users"
			onRefresh={tab === "users" ? () => refetch() : undefined}
			isRefreshing={isFetching}
			headerSlot={
				tab === "users" && (
					<div className="flex items-center gap-2">
						<SearchInput
							value={searchInput}
							onChange={setSearchInput}
							onSearch={handleSearch}
							onClear={handleClear}
							placeholder="Search users..."
						/>
						<CreateUserDialog />
					</div>
				)
			}
		>
			{canSeeAudit ? (
				<Tabs
					value={tab}
					onValueChange={(v) => setTab(v === "audit" ? "audit" : "users")}
				>
					<TabsList>
						<TabsTrigger value="users">Users</TabsTrigger>
						<TabsTrigger value="audit">Session audit</TabsTrigger>
					</TabsList>
					<TabsContent value="users">{usersList}</TabsContent>
					<TabsContent value="audit">
						<SessionEventsTable />
					</TabsContent>
				</Tabs>
			) : (
				usersList
			)}
		</PageShell>
	);
}
