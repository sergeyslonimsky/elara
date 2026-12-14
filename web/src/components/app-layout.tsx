import { Outlet } from "react-router";
import { AppHeader } from "@/components/app-header";
import { AppSidebar } from "@/components/app-sidebar";
import { DemoWelcomeModal } from "@/components/demo-welcome-modal";
import { SidebarInset, SidebarProvider } from "@/components/ui/sidebar";

export function AppLayout() {
	return (
		<SidebarProvider>
			<AppSidebar />
			{/* min-w-0: a flex item otherwise grows to its widest child, so a wide
			    table stretched the whole page instead of scrolling in its wrapper. */}
			<SidebarInset className="min-w-0">
				<AppHeader />
				<Outlet />
			</SidebarInset>
			<DemoWelcomeModal />
		</SidebarProvider>
	);
}
