import { expect, test } from "vitest";
import { caseTitle, citation, place } from "./format";

test("citations read the way lawyers write them", () => {
  expect(
    [
      "INSC:2022:1212",
      "SCR:2022:10:102",
      "SCR:1995:S3:533",
      "SCR:1973:S:1",
      "SCR:1951:0:525",
      "SCC:2017:10:1",
      "AIR:1973:SC:1461",
      "HC:2023:DHC:1234",
      "NEW:1",
    ].map(citation),
  ).toEqual([
    "2022 INSC 1212",
    "[2022] 10 S.C.R. 102",
    "[1995] Supp. (3) S.C.R. 533",
    "[1973] Supp. S.C.R. 1",
    "[1951] S.C.R. 525",
    "(2017) 10 SCC 1",
    "AIR 1973 SC 1461",
    "2023:DHC:1234",
    "NEW:1",
  ]);
});
test("the place is a paragraph only when the judgment has them", () => {
  expect(place({ paragraph: 22, page: 118 })).toBe("para 22");
  expect(place({ paragraph: 0, page: 838 })).toBe("page 838");
});
test("case titles", () => {
  expect(caseTitle("PAWAN KUMAR GOEL versus STATE OF U.P. & ANOTHER")).toBe(
    "Pawan Kumar Goel v. State of U.P. & Another",
  );
});
