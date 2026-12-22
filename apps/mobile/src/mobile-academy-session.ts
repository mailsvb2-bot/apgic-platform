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
