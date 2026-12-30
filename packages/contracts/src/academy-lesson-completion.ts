import {academyAuthorityRejected,academyEnrollmentIsActive} from "./academy-access.ts";
import type {EnrollmentProgress,ResumeEnrollment} from "./academy-enrollment-resume.ts";

const uuid=/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/i;
export type CompleteLessonSelection={id:string;kind:"READING"|"VIDEO"};
type LessonProjection={owner?:string;enrolled:ResumeEnrollment;lessons:{id:string;kind:string;completed?:boolean;available?:boolean}[];progress:EnrollmentProgress|null};
export function academyConfirmedLessonPath(enrollment:string,lesson:string){
 if(!uuid.test(enrollment)||!uuid.test(lesson))throw Error("ACADEMY_LESSON_INVALID");
 return "/v1/academy/enrollments/"+enrollment+"/lessons/"+lesson+"/complete/confirmed-owner";
}
export async function confirmAcademyLesson<P extends LessonProjection>(
 owner:string,enrollment:Pick<ResumeEnrollment,"id"|"version_id">,lesson:CompleteLessonSelection,current:()=>boolean,
 read:()=>Promise<P>,write:(path:string,owner:string)=>Promise<unknown>
):Promise<{projection:P;confirmed:boolean;acknowledged:boolean;attempted:boolean}|null>{
 const path=academyConfirmedLessonPath(enrollment.id,lesson.id);
 if(!uuid.test(owner)||!uuid.test(enrollment.version_id)||!["READING","VIDEO"].includes(lesson.kind))throw Error("ACADEMY_LESSON_INVALID");
 const scoped=async()=>{
  if(!current())return null;
  const projection=await read();if(!current())return null;
  const rows=projection.lessons.filter(item=>item.id===lesson.id);
  if(projection.owner!==owner||projection.enrolled.id!==enrollment.id||projection.enrolled.version_id!==enrollment.version_id||!academyEnrollmentIsActive(projection.enrolled)||rows.length!==1||rows[0].kind!==lesson.kind||(rows[0].completed!==undefined&&typeof rows[0].completed!=="boolean"))throw Object.assign(Error("Доступ к выбранному уроку не подтверждён."),{status:403});
  return {projection,row:rows[0]};
 };
 const before=await scoped();if(!before)return null;
 const completed=(value:NonNullable<Awaited<ReturnType<typeof scoped>>>)=>value.row.completed===true&&value.projection.progress!==null&&
  value.projection.progress.completed===value.projection.lessons.filter(item=>item.completed===true).length&&value.projection.progress.total===value.projection.lessons.length;
 if(before.row.completed||before.row.available===false||before.projection.enrolled.state!=="ACTIVE")return {projection:before.projection,confirmed:completed(before),acknowledged:false,attempted:false};
 if(!current())return null;
 let acknowledged=false;
 try{const receipt=await write(path,owner);acknowledged=!!receipt&&typeof receipt==="object"&&(receipt as {state?:unknown}).state==="COMPLETED";}
 catch(error){if(!current())return null;if(academyAuthorityRejected(error))throw error;}
 // A business rejection (including a video that has not been fully delivered)
 // or lost acknowledgement does not authorize learning. Only the exact
 // current signed projection can establish the fact, without a second write.
 const after=await scoped();if(!after)return null;
 return {projection:after.projection,confirmed:completed(after),acknowledged,attempted:true};
}
