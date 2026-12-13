import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { render, screen, within } from "@testing-library/react";
import { describe, expect, test } from "vite-plus/test";
import {
	ClientType,
	type Session,
	SessionSchema,
	SessionStatus,
} from "@/gen/elara/session/v1/session_pb";
import { TestProviders } from "@/test/test-utils";
import { SessionTable } from "./session-table";

const HOUR = 60 * 60 * 1000;

function session(init: MessageInitShape<typeof SessionSchema> = {}): Session {
	return create(SessionSchema, {
		handle: "AAAAAAAAAAAAAAAA",
		clientType: ClientType.WEB,
		status: SessionStatus.ACTIVE,
		ip: "10.0.0.1",
		userAgent: "Firefox",
		createdAt: timestampFromDate(new Date(Date.now() - 2 * HOUR)),
		lastSeenAt: timestampFromDate(new Date(Date.now() - HOUR)),
		expiresAt: timestampFromDate(new Date(Date.now() + 6 * HOUR)),
		...init,
	});
}

describe("SessionTable", () => {
	test("marks the current session", () => {
		render(
			<TestProviders>
				<SessionTable
					sessions={[
						session({ handle: "current000000000", current: true }),
						session({
							handle: "other00000000000",
							clientType: ClientType.CLI,
							userAgent: "elara-cli",
						}),
					]}
					emptyDescription="none"
				/>
			</TestProviders>,
		);

		const rows = screen.getAllByRole("row").slice(1);
		expect(rows).toHaveLength(2);
		expect(within(rows[0]).getByText("This session")).toBeInTheDocument();
		expect(within(rows[1]).queryByText("This session")).not.toBeInTheDocument();
		expect(within(rows[1]).getByText("CLI")).toBeInTheDocument();
		expect(within(rows[1]).getByText("elara-cli")).toBeInTheDocument();
	});

	test("shows status badges and row actions when asked", () => {
		render(
			<TestProviders>
				<SessionTable
					sessions={[
						session({ status: SessionStatus.REVOKED }),
						session({ handle: "BBBBBBBBBBBBBBBB" }),
					]}
					showStatus
					renderAction={(s) => <button type="button">act {s.handle}</button>}
					emptyDescription="none"
				/>
			</TestProviders>,
		);

		expect(screen.getByText("revoked")).toBeInTheDocument();
		expect(screen.getByText("active")).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: "act BBBBBBBBBBBBBBBB" }),
		).toBeInTheDocument();
	});

	test("renders the empty state", () => {
		render(
			<TestProviders>
				<SessionTable sessions={[]} emptyDescription="Nothing here." />
			</TestProviders>,
		);

		expect(screen.getByText("No sessions")).toBeInTheDocument();
		expect(screen.getByText("Nothing here.")).toBeInTheDocument();
		expect(screen.queryByRole("table")).not.toBeInTheDocument();
	});
});
