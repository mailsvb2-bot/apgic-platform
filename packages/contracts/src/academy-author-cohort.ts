const uuid=(x:unknown):x is string=>typeof x==="string"&&/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i.test(x);
export type AuthorCohortInput={label:string;capacity:number;starts_at:string;enrollment_closes_at:string|null};
export type AuthorCohortIntent={owner:string;version:string;requestID:string;input:AuthorCohortInput};
export type AuthorCohort={id:string;version_id:string;label:string;capacity:number;members:number;starts_at:string;enrollment_closes_at?:string};
export function authorCohortIntent(owner:string,version:string,requestID:string,input:AuthorCohortInput):AuthorCohortIntent{
 const normalized={...input,label:input.label.trim()};
 if(!uuid(owner)||!uuid(version)||!uuid(requestID)||!normalized.label||new TextEncoder().encode(normalized.label).length>160||!Number.isInteger(input.capacity)||input.capacity<1||input.capacity>100000||!Number.isFinite(Date.parse(input.starts_at))||input.enrollment_closes_at!==null&&(!Number.isFinite(Date.parse(input.enrollment_closes_at))||Date.parse(input.enrollment_closes_at)>Date.parse(input.starts_at)))throw Error("Проверьте название, число мест и даты потока.");
 return {owner,version,requestID,input:normalized};
}
export function authorCohortPath(intent:AuthorCohortIntent,read=false):string{
 return "/v1/academy/versions/"+encodeURIComponent(intent.version)+"/cohorts/confirmed-owner"+(read?"?request_id="+encodeURIComponent(intent.requestID):"");
}
export function requireAuthorCohortReceipt(value:unknown,intent:AuthorCohortIntent):AuthorCohort{
 const p=value as {identity_id?:string;request_id?:string;cohort?:AuthorCohort}|null;const item=p?.cohort;
 if(p?.identity_id!==intent.owner)throw Object.assign(Error("Сессия автора изменена."),{status:403});
 if(p.request_id!==intent.requestID||!item||!uuid(item.id)||item.version_id!==intent.version||item.label!==intent.input.label||item.capacity!==intent.input.capacity||!Number.isInteger(item.members)||item.members<0||item.members>item.capacity||Date.parse(item.starts_at)!==Date.parse(intent.input.starts_at)||(intent.input.enrollment_closes_at===null?item.enrollment_closes_at!==undefined&&item.enrollment_closes_at!==null:Date.parse(item.enrollment_closes_at??"")!==Date.parse(intent.input.enrollment_closes_at)))throw Error("Точное создание потока не подтверждено.");
 return item;
}
export async function confirmAuthorCohort(intent:AuthorCohortIntent,request:(path:string,body:AuthorCohortInput|undefined,headers:Record<string,string>)=>Promise<unknown>,current:()=>boolean,readOnly=false):Promise<AuthorCohort|null>{
 if(!current())return null;
 const headers={"X-Academy-Identity":intent.owner,"Idempotency-Key":intent.requestID};
 let acknowledged:string|undefined;
 if(!readOnly){
  try{const response=await request(authorCohortPath(intent),intent.input,headers);if(!current())return null;acknowledged=requireAuthorCohortReceipt(response,intent).id;}
  catch(error){if(!current())return null;const status=(error as {status?:number})?.status;if(status!==undefined&&status>=400&&status<500)throw error;}
 }
 const value=await request(authorCohortPath(intent,true),undefined,headers);
 if(!current())return null;
 const item=requireAuthorCohortReceipt(value,intent);if(acknowledged&&acknowledged!==item.id)throw Error("Ответ создания противоречит сохранённому потоку.");return item;
}
