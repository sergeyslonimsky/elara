import { describe, expect, it } from "vite-plus/test";
import { appTableFeatures } from "./table";

describe("appTableFeatures", () => {
	it("registers row sorting with a sorted row model and built-in sortFns", () => {
		expect(appTableFeatures.rowSortingFeature).toBeDefined();
		expect(typeof appTableFeatures.sortedRowModel).toBe("function");
		expect(Object.keys(appTableFeatures.sortFns)).toEqual(
			expect.arrayContaining(["alphanumeric", "basic", "datetime", "text"]),
		);
	});
});
