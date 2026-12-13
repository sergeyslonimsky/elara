import { useAbility } from "@/auth/ability-context";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import type { User } from "@/gen/elara/user/v1/user_pb";
import { GroupsTab } from "./groups-tab";
import { ProfileTab } from "./profile-tab";
import { SessionsTab } from "./sessions-tab";

interface UserDetailTabsProps {
	user: User;
	visibleGroupIds: string[];
	membershipVersion: bigint;
}

export function UserDetailTabs({
	user,
	visibleGroupIds,
	membershipVersion,
}: Readonly<UserDetailTabsProps>) {
	// Same gate as the header's user actions: managing a user's sessions is a
	// User:write operation on the server (plus an anti-escalation check there).
	const canManageSessions = useAbility().can("write", "User");

	return (
		<Tabs defaultValue="profile">
			<TabsList>
				<TabsTrigger value="profile">Profile</TabsTrigger>
				<TabsTrigger value="groups">Groups</TabsTrigger>
				{canManageSessions && (
					<TabsTrigger value="sessions">Sessions</TabsTrigger>
				)}
			</TabsList>
			<TabsContent value="profile">
				<ProfileTab user={user} />
			</TabsContent>
			<TabsContent value="groups">
				<GroupsTab
					user={user}
					visibleGroupIds={visibleGroupIds}
					membershipVersion={membershipVersion}
				/>
			</TabsContent>
			{canManageSessions && (
				<TabsContent value="sessions">
					<SessionsTab userId={user.id} />
				</TabsContent>
			)}
		</Tabs>
	);
}
