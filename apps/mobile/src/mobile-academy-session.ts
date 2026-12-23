import {academyAuthorityRejected} from "../../../packages/contracts/src/academy-access.ts";
// Authorization failures are not optional Academy metadata failures.
// Keep one explicit policy for all native Academy requests.
export class AcademyAccessError extends Error {
 readonly status:number;
 constructor(status:number,message:string){
  super(message);
  this.name="AcademyAccessError";
  this.status=status;
 }
}
export function academySessionRejected(error:unknown):boolean {
 return academyAuthorityRejected(error);
}
export async function academyOptional<T>(request:Promise<T>,fallback:T,requiresActiveEnrollment=false):Promise<T>{
 try{return await request}
 catch(error){
  // Failing open here could expose private enrollments from a previous identity.
  if(academyAuthorityRejected(error,requiresActiveEnrollment))throw error;
  return fallback;
 }
}


// Bound optional native metadata reads; timed-out metadata must not lock
// a verified reading lesson indefinitely.
export async function academyReadWithDeadline<T>(read:(signal:AbortSignal)=>Promise<T>,timeoutMs:number):Promise<T>{
 const controller=new AbortController();
 let timer:ReturnType<typeof setTimeout>|undefined;
 try{
  return await Promise.race([read(controller.signal),new Promise<never>((_,reject)=>{
   timer=setTimeout(()=>{controller.abort();reject(new Error("ACADEMY_READ_TIMEOUT"));},timeoutMs);
  })]);
 }finally{if(timer!==undefined)clearTimeout(timer);}
}

/** A native write may finish after account change, screen closure or backgrounding.
 * A transport acknowledgement alone is not a learner projection.
 * Re-read the same enrollment before exposing either results or business errors.
 */
export async function academyMutationReadback<T,R>(
 isCurrent:()=>boolean,write:(signal:AbortSignal)=>Promise<T>,readback:()=>Promise<R>,writeDeadlineMs=15000,
):Promise<{value:T;projection:R;error?:never}|{value?:never;projection:R;error:unknown}|null>{
 let value:T|undefined;
 let failure:unknown;
 let failed=false;
 if(!isCurrent())return null;
 try{value=await academyReadWithDeadline(write,writeDeadlineMs)}catch(error){failed=true;failure=error;}
 if(!isCurrent())return null;
 if(failed&&academySessionRejected(failure))throw failure;
 try{
  const projection=await readback();
  if(!isCurrent())return null;
  if(failed)return {projection,error:failure};
  return {value:value as T,projection};
 }catch(error){
  if(!isCurrent())return null;
  throw error;
 }
}

export function nativeAcademyLessonCompletionPath(enrollmentID:string,lessonID:string):string{
 return `/v1/academy/enrollments/${encodeURIComponent(enrollmentID)}/lessons/${encodeURIComponent(lessonID)}/complete`;
}
