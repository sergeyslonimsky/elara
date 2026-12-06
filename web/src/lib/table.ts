import {
	type CellData,
	type Column,
	type ColumnDef,
	createSortedRowModel,
	type RowData,
	rowSortingFeature,
	sortFns,
	tableFeatures,
} from "@tanstack/react-table";

/**
 * The single TanStack Table feature set shared by every table in the app.
 *
 * Only row sorting is used. The sorted row model is a no-op for tables that
 * set `manualSorting` (server-sorted lists), and the built-in `sortFns`
 * registry keeps v8's "auto" sort-function inference for client-sorted
 * columns that don't declare their own `sortFn`.
 *
 * Kept at module scope so the reference is stable across renders.
 */
export const appTableFeatures = tableFeatures({
	rowSortingFeature,
	sortedRowModel: createSortedRowModel(),
	sortFns,
});

export type AppTableFeatures = typeof appTableFeatures;

export type AppColumnDef<
	TData extends RowData,
	TValue extends CellData = CellData,
> = ColumnDef<AppTableFeatures, TData, TValue>;

export type AppColumn<
	TData extends RowData,
	TValue extends CellData = CellData,
> = Column<AppTableFeatures, TData, TValue>;
