/** Shared UI eligibility only. The server still owns enrollment and lesson access. */
type CourseAccess = {id:string;access_mode?:string};
type EnrollmentAccess = {id:string;version_id:string;state:string;access_state?:string};

export function academyCanRequestEnrollment(course:CourseAccess, verifiedCourseIDs:readonly string[]):boolean {
  return Boolean(course.id)&&(course.access_mode==="FREE"||verifiedCourseIDs.includes(course.id));
}

export function academyEnrollmentIsActive(enrollment:EnrollmentAccess):boolean {
  return Boolean(enrollment.id&&enrollment.version_id)&&enrollment.access_state==="ACTIVE"&&(enrollment.state==="ACTIVE"||enrollment.state==="COMPLETED");
}

export function academyEnrollmentStillActive(selected:Pick<EnrollmentAccess,"id"|"version_id">, list:readonly EnrollmentAccess[]):boolean {
  return Boolean(selected.id&&selected.version_id)&&list.some(item=>item.id===selected.id&&item.version_id===selected.version_id&&academyEnrollmentIsActive(item));
}

/** One bounded read lifecycle for every visible private Academy projection.
 * The view owns invalidation. Never overlap reads, repopulate a disposed view,
 * or treat a failed transport as evidence of continuing access.
 */
function watchAcademyAuthority<D>(
  read:(signal:AbortSignal)=>Promise<D>,
  current:()=>boolean,
  check:(data:D)=>Error|undefined,
  verified:(data:D)=>void,
  lost:(error:unknown,data?:D)=>void,
  intervalMs:number,deadlineMs:number,
):()=>void {
  let stopped=false;
  let next:ReturnType<typeof setTimeout>|undefined;
  let controller:AbortController|undefined;
  const stop=()=>{
    stopped=true;
    if(next!==undefined)clearTimeout(next);
    controller?.abort();
  };
  const verify=async()=>{
    if(stopped||!current())return stop();
    const request=new AbortController();
    controller=request;
    let deadline:ReturnType<typeof setTimeout>|undefined;
    try{
      const data=await Promise.race([read(request.signal),new Promise<never>((_,reject)=>{
        deadline=setTimeout(()=>{request.abort();reject(new Error("ACADEMY_AUTHORITY_TIMEOUT"));},deadlineMs);
      })]);
      if(stopped||!current())return stop();
      const reason=check(data);
      if(reason){stop();lost(reason,data);return;}
      verified(data);
    }catch(error){
      if(!stopped&&current()){stop();lost(error);}
    }finally{
      if(deadline!==undefined)clearTimeout(deadline);
      controller=undefined;
      if(!stopped&&current())next=setTimeout(()=>void verify(),intervalMs);
    }
  };
  void verify();
  return stop;
}

export function watchAcademyEnrollment<E extends EnrollmentAccess>(
  selected:Pick<EnrollmentAccess,"id"|"version_id">,
  read:(signal:AbortSignal)=>Promise<{enrollments:E[]}>,
  current:()=>boolean,
  verified:(enrollments:E[])=>void,
  lost:(error:unknown,enrollments?:E[])=>void,
  intervalMs=1000,deadlineMs=2000,
):()=>void {
  return watchAcademyAuthority(read,current,data=>{
    if(!Array.isArray(data?.enrollments))throw new Error("ACADEMY_INVALID_ENROLLMENTS");
    if(!academyEnrollmentStillActive(selected,data.enrollments))return new Error("ACADEMY_ENROLLMENT_NOT_CURRENT");
  },data=>verified(data.enrollments),(error,data)=>lost(error,data?.enrollments),intervalMs,deadlineMs);
}

type AuthorOutline={version_id:string;state:string;modules:unknown[];lessons:unknown[]};

export function academyAuthorOutlineIsValid(versionID:string,outline:AuthorOutline):boolean {
  return Boolean(versionID)&&outline?.version_id===versionID&&
    ["DRAFT","PUBLISHED"].includes(outline.state)&&Array.isArray(outline.modules)&&Array.isArray(outline.lessons);
}

/** Author preview is a snapshot, not an enrollment. A changed lesson, state,
 * or version requires reopening; the watcher never replaces private content.
 */
export function watchAcademyAuthorOutline<O extends AuthorOutline>(
  selected:O,
  read:(signal:AbortSignal)=>Promise<O>,
  current:()=>boolean,
  lost:(error:unknown)=>void,
  intervalMs=1000,deadlineMs=2000,
):()=>void {
  const snapshot=JSON.stringify(selected);
  return watchAcademyAuthority(read,current,data=>{
    if(!academyAuthorOutlineIsValid(selected.version_id,data)||JSON.stringify(data)!==snapshot)
      return new Error("ACADEMY_AUTHOR_PREVIEW_CHANGED");
  },()=>{},lost,intervalMs,deadlineMs);
}

/** 401 invalidates identity; 402/403/404 on a bound enrollment also deny its contents. */
export function academyAuthorityRejected(error:unknown,enrollmentBound=false):boolean {
  const status=(error as {status?:unknown}|null)?.status;
  return status===401||(enrollmentBound&&(status===402||status===403||status===404));
}

type ReadAcademy = <T>(path:string,essential:boolean)=>Promise<T>;
type OptionalList<T>={ok:boolean;items:T[]};

async function optionalList<T>(request:Promise<T[]>,enrollmentBound:boolean):Promise<OptionalList<T>> {
  try {
    const items=await request;
    if(!Array.isArray(items))throw new Error("ACADEMY_INVALID_METADATA");
    return {ok:true,items};
  }catch(error){
    if(academyAuthorityRejected(error,enrollmentBound))throw error;
    return {ok:false,items:[]};
  }
}

/** A lesson read and its private ancillary reads have one authority boundary
 * on web, Android and iOS. Metadata outages are optional; denied access is not.
 */
export async function readAcademyLearning<L,A,P,C>(enrollmentID:string,read:ReadAcademy){
  const base=`/v1/academy/enrollments/${encodeURIComponent(enrollmentID)}`;
  const [data,history,review,groups]=await Promise.all([
    read<{lessons:L[]}>(base+"/learn",true),
    optionalList(read<{attempts:A[]}>(base+"/attempts",false).then(r=>r.attempts),true),
    optionalList(read<{appeals:P[]}>("/v1/academy/me/appeals",false).then(r=>r.appeals),false),
    optionalList(read<{cohorts:C[]}>(base+"/cohorts",false).then(r=>r.cohorts),true),
  ]);
  if(!Array.isArray(data.lessons))throw new Error("ACADEMY_INVALID_LESSONS");
  return {lessons:data.lessons,history,review,groups};
}

export type AcademyReviewAttempt={
  attempt_id:string;enrollment_id:string;lesson_id:string;attempt_no:number;
  response_text:string;submitted_at:string;rubric_version:string;passing_score:number;
  course_title:string;lesson_title:string;
};
export type AcademyReviewDecision={
  attempt:Pick<AcademyReviewAttempt,"attempt_id"|"enrollment_id"|"lesson_id"|"attempt_no"|"rubric_version"|"passing_score">;
  input:{score:number;evidence_ref:string};
};

/** Preserve the exact human decision across ambiguous transport failures.
 * The server alone grades the attempt and returns the persisted receipt. */
export function academyReviewDecision(attempt:AcademyReviewAttempt,score:number,evidence:string):AcademyReviewDecision {
  if(!attempt.attempt_id||!attempt.enrollment_id||!attempt.lesson_id||!attempt.rubric_version||
    !Number.isInteger(attempt.attempt_no)||attempt.attempt_no<1||
    !Number.isInteger(attempt.passing_score)||attempt.passing_score<0||attempt.passing_score>100||
    !Number.isInteger(score)||score<0||score>100||!evidence.trim())throw new Error("Укажите целую оценку от 0 до 100 и основание решения.");
  return {attempt:{attempt_id:attempt.attempt_id,enrollment_id:attempt.enrollment_id,lesson_id:attempt.lesson_id,
    attempt_no:attempt.attempt_no,rubric_version:attempt.rubric_version,passing_score:attempt.passing_score},
    input:{score,evidence_ref:evidence.trim()}};
}
export function academyReviewReceiptMatches(decision:AcademyReviewDecision,value:unknown):boolean {
  const receipt=value as {id?:string;enrollment_id?:string;lesson_id?:string;attempt_no?:number;rubric_version?:string;
    score?:number;result?:string;evaluated_at?:string}|null;
  const {attempt,input}=decision;
  return !!receipt&&receipt.id===attempt.attempt_id&&receipt.enrollment_id===attempt.enrollment_id&&
    receipt.lesson_id===attempt.lesson_id&&receipt.attempt_no===attempt.attempt_no&&receipt.rubric_version===attempt.rubric_version&&
    receipt.score===input.score&&receipt.result===(input.score>=attempt.passing_score?"PASSED":"FAILED")&&
    typeof receipt.evaluated_at==="string"&&Number.isFinite(Date.parse(receipt.evaluated_at));
}
export function academyReviewPath(decision:AcademyReviewDecision):string {
  return "/v1/academy/attempts/"+encodeURIComponent(decision.attempt.attempt_id)+"/evaluate";
}

export function watchAcademyReviewQueue(
  read:(signal:AbortSignal)=>Promise<{attempts:AcademyReviewAttempt[]}>,
  current:()=>boolean,verified:(items:AcademyReviewAttempt[])=>void,lost:(error:unknown)=>void,
  intervalMs=1000,deadlineMs=2000,
):()=>void {
  return watchAcademyAuthority(read,current,data=>{
    if(!Array.isArray(data?.attempts))return new Error("ACADEMY_INVALID_REVIEW_QUEUE");
  },data=>verified(data.attempts),lost,intervalMs,deadlineMs);
}
