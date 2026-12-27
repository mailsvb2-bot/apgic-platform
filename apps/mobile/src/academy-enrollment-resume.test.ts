import {test} from "node:test";
import assert from "node:assert/strict";
import {academyEnrollmentPagePath,requireAcademyEnrollmentPage,academyMergeExactEnrollment,requireAcademyCurrentEnrollment,academyChangedEnrollment,AcademyEnrollmentChanged} from "../../../packages/contracts/src/academy-enrollment-resume.ts";
import {readNativeAcademyEnrollmentPage} from "./mobile-academy-resume.ts";
const id="00000000-0000-4000-8000-000000000001",old="00000000-0000-4000-8000-000000000002",owner="00000000-0000-4000-8000-000000000003",foreign="00000000-0000-4000-8000-000000000004",version="00000000-0000-4000-8000-000000000005";
const row={id:old,version_id:version,state:"ACTIVE",access_state:"ACTIVE",identity_id:owner};
const exact={identity_id:owner,enrollments:[row],progress:{action:"CONTINUE_LESSON",total:2,completed:1,next_lesson_id:id}};
test("exact selected owner read and old cursor are separate without guessing access",async()=>{
 let calls=0;const page=await readNativeAcademyEnrollmentPage(async(path,headers)=>{calls++;assert.equal(path,"/v1/academy/my-enrollments?selected="+old);assert.equal(headers?.["X-Academy-Identity"],owner);return exact},"",old,owner);
 assert.equal(page.progress?.next_lesson_id,id);assert.equal(calls,1);
 assert.equal(academyEnrollmentPagePath(id),"/v1/academy/my-enrollments?after="+id);assert.throws(()=>academyEnrollmentPagePath(id,old));
 assert.throws(()=>requireAcademyEnrollmentPage(exact,foreign,old));assert.throws(()=>requireAcademyEnrollmentPage(exact,owner,id));
 assert.throws(()=>requireAcademyEnrollmentPage({...exact,next_cursor:id},owner,old));
});
test("revoked, completed and pending evidence cannot imply an actionable lesson",()=>{
 const denied={...exact,enrollments:[{...row,access_state:"REVOKED"}],progress:{action:"ACCESS_REVOKED",total:0,completed:0}};
 assert.equal(requireAcademyEnrollmentPage(denied,owner,old).progress?.action,"ACCESS_REVOKED");
 for(const progress of [{...exact.progress,completed:3},{...exact.progress,action:"WAIT_REVIEW"},{...exact.progress,action:"ACCESS_REVOKED"},{...exact.progress,next_lesson_id:"foreign"}])assert.throws(()=>requireAcademyEnrollmentPage({...exact,progress},owner,old));
 assert.throws(()=>requireAcademyEnrollmentPage({...denied,progress:exact.progress},owner,old));
 assert.deepEqual(academyMergeExactEnrollment([{...row,id}],exact.enrollments),[{...row,id}]);
});

test("validated same-owner replacement is metadata only; missing and foreign fail closed",()=>{
 const replacement={...row,access_state:"REVOKED",course_title:"Course",version_no:1,body:"Never preserve private content"};
 const revoked={...exact,enrollments:[replacement],progress:{action:"ACCESS_REVOKED",total:0,completed:0}};
 let changed:unknown;
 try{requireAcademyCurrentEnrollment(requireAcademyEnrollmentPage(revoked,owner,old),row)}catch(error){changed=error}
 assert.ok(changed instanceof AcademyEnrollmentChanged);
 const confirmed=academyChangedEnrollment(changed,owner);
 assert.equal(confirmed?.access_state,"REVOKED");assert.equal(confirmed?.course_title,"Course");assert.ok(!("body" in confirmed!));
 assert.equal(academyChangedEnrollment(changed,foreign),undefined);
 assert.throws(()=>requireAcademyCurrentEnrollment(requireAcademyEnrollmentPage({...exact,enrollments:[{...row,version_id:id,version_no:2}]},owner,old),row),AcademyEnrollmentChanged);
 assert.throws(()=>requireAcademyEnrollmentPage({...exact,identity_id:foreign,enrollments:[{...row,identity_id:foreign}]},owner,old),error=>!(error instanceof AcademyEnrollmentChanged)&&(error as {status:number}).status===403);
 assert.throws(()=>requireAcademyEnrollmentPage({...exact,enrollments:[{...row,version_id:undefined}]},owner,old),error=>!(error instanceof AcademyEnrollmentChanged)&&(error as {status:number}).status===403);
});
