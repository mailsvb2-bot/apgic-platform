const uuid=/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/i;
export type FreeEnrollmentIntent={owner:string;course:string;version:string};
export type FreeEnrollment={id:string;identity_id:string;course_id:string;version_id:string;entitlement_id:string;state:"ACTIVE"|"COMPLETED";access_state:"ACTIVE"};
export function freeEnrollmentIntent(owner:string,course:string,version:string):FreeEnrollmentIntent{
 if(![owner,course,version].every(value=>uuid.test(value)))throw Error("Сессия или выбранная версия курса не подтверждены.");
 return {owner,course,version};
}
export function requireFreeEnrollment(value:unknown,intent:FreeEnrollmentIntent):FreeEnrollment{
 const row=value as FreeEnrollment|null;
 if(!row||!uuid.test(row.id)||!uuid.test(row.entitlement_id)||row.identity_id!==intent.owner||
  row.course_id!==intent.course||row.version_id!==intent.version||!["ACTIVE","COMPLETED"].includes(row.state)||row.access_state!=="ACTIVE")
  throw Object.assign(Error("Точное зачисление не подтверждено сервером."),{status:403});
 return row;
}
export class FreeEnrollmentUnconfirmed extends Error{
 constructor(){super("Зачисление пока не подтверждено. Проверьте именно выбранную версию без повторной записи.");}
}
type Request=(path:string,body:unknown,headers:Record<string,string>)=>Promise<unknown>;
export async function confirmFreeEnrollment(intent:FreeEnrollmentIntent,request:Request,current:()=>boolean,readOnly=false):Promise<FreeEnrollment|null>{
 const scope=freeEnrollmentIntent(intent.owner,intent.course,intent.version);
 const path="/v1/academy/courses/"+encodeURIComponent(scope.course)+"/enroll-free";
 const body={version_id:scope.version},headers={"X-Academy-Identity":scope.owner};
 if(!current())return null;
 const read=async()=>{try{return await request(path+"?"+new URLSearchParams(body),undefined,headers);}catch(error){
  if([401,402,403,409].includes((error as {status?:number}|null)?.status??0))throw error;
  throw new FreeEnrollmentUnconfirmed();
 }};
 let result:unknown;
 if(readOnly)result=await read();
 else try{result=await request(path,body,headers)}catch(error){
  if(!current())return null;
  const code=(error as {status?:number}|null)?.status;
  if(typeof code==="number"&&code>=400&&code<500&&code!==408&&code!==429)throw error;
  result=await read();
 }
 if(!current())return null;
 return requireFreeEnrollment(result,scope);
}
