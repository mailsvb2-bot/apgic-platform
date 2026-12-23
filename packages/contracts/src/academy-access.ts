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
