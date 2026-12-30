import {test} from "node:test";
import assert from "node:assert/strict";
import {academyAuthorReportPath,requireAcademyAuthorReport} from "../../../packages/contracts/src/academy-author-report.ts";
const owner="aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",foreign="bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb";
const metrics={enrollments:0,completed:0,active_access:0,pending_assessments:0,passed_assessments:0};
const rows=Array.from({length:100},(_,i)=>({course_id:`cccccccc-cccc-4ccc-8ccc-${String(i).padStart(12,"0")}`,title:"Course",...metrics}));
const page={identity_id:owner,totals:{course_count:101,...metrics,enrollments:1,completed:1},courses:rows,next_cursor:rows.at(-1)!.course_id,gross_captures:[],revenue_state:"GROSS_CAPTURED_ONLY"};
test("full teaching totals and exact continuation are not inferred from a bounded page",()=>{
 assert.equal(requireAcademyAuthorReport(page,owner).totals?.enrollments,1);
 assert.equal(academyAuthorReportPath(page.next_cursor),`/v1/academy/author/report?after=${page.next_cursor}`);
 assert.throws(()=>requireAcademyAuthorReport(page,foreign));
 assert.throws(()=>requireAcademyAuthorReport({...page,next_cursor:rows[0].course_id},owner));
 assert.throws(()=>requireAcademyAuthorReport({...page,totals:{...page.totals,course_count:99}},owner));
 assert.throws(()=>requireAcademyAuthorReport({...page,courses:[rows[0],rows[0]]},owner));
 assert.throws(()=>requireAcademyAuthorReport(page,owner,page.next_cursor));
});
test("legacy report is only an initial page and cannot authorize modern continuation or totals",()=>{
 const legacy={courses:[],gross_captures:[],revenue_state:"UNAVAILABLE"};
 assert.equal(requireAcademyAuthorReport(legacy).totals,undefined);
 assert.throws(()=>requireAcademyAuthorReport(legacy,owner));
 assert.throws(()=>requireAcademyAuthorReport(legacy,undefined,page.next_cursor));
 assert.throws(()=>requireAcademyAuthorReport({...legacy,next_cursor:page.next_cursor}));
});
