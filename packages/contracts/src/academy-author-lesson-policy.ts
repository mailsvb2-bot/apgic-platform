const uuid=(x:unknown):x is string=>typeof x==="string"&&/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i.test(x);
const timestamp=(x:unknown):x is string|null=>x===null||typeof x==="string"&&Number.isFinite(Date.parse(x));
export type PolicyScope={owner:string;course:string;version:string;lesson:string;kind:"READING"|"VIDEO"|"ASSESSMENT"};
export type PolicyValues={release_at:string|null;deadline_at:string|null;max_attempts:number|null;submission_deadline:string|null};
export type AuthorLessonPolicy=PolicyValues&{identity_id:string;course_id:string;version_id:string;lesson_id:string;kind:PolicyScope["kind"];state:string;revision:string};
export type PolicyChange=PolicyValues&{expected_revision:string};
export function policyPath(scope:PolicyScope):string{
 if(![scope.owner,scope.course,scope.version,scope.lesson].every(uuid))throw Error("Урок не подтверждён.");
 return "/v1/academy/lessons/"+encodeURIComponent(scope.lesson)+"/policy/confirmed-owner";
}
export function requireLessonPolicy(value:unknown,scope:PolicyScope):AuthorLessonPolicy{
 const p=value as AuthorLessonPolicy|null;
 if(!p||p.identity_id!==scope.owner||p.course_id!==scope.course||p.version_id!==scope.version||p.lesson_id!==scope.lesson||p.kind!==scope.kind)throw Object.assign(Error("Урок или сессия автора изменились."),{status:403});
 if(!["DRAFT","PUBLISHED","RETIRED"].includes(p.state)||typeof p.revision!=="string"||!/^[a-f0-9]{64}$/.test(p.revision)||!timestamp(p.release_at)||!timestamp(p.deadline_at)||!timestamp(p.submission_deadline)||p.release_at!==null&&p.deadline_at!==null&&Date.parse(p.deadline_at)<=Date.parse(p.release_at)||(p.kind==="ASSESSMENT"?!Number.isInteger(p.max_attempts)||Number(p.max_attempts)<1||Number(p.max_attempts)>100:p.max_attempts!==null||p.submission_deadline!==null))throw Error("Сохранённые правила урока не подтверждены.");
 return p;
}
export function policyValues(p:PolicyValues):PolicyValues{return {release_at:p.release_at,deadline_at:p.deadline_at,max_attempts:p.max_attempts,submission_deadline:p.submission_deadline};}
const sameTime=(a:string|null,b:string|null)=>a===null&&b===null||a!==null&&b!==null&&Date.parse(a)===Date.parse(b);
export function equalPolicyValues(a:PolicyValues,b:PolicyValues):boolean{return sameTime(a.release_at,b.release_at)&&sameTime(a.deadline_at,b.deadline_at)&&a.max_attempts===b.max_attempts&&sameTime(a.submission_deadline,b.submission_deadline);}
export type PolicyRequest=(path:string,body:PolicyChange|undefined,owner:string,signal:AbortSignal)=>Promise<unknown>;
export async function readAuthorLessonPolicy(scope:PolicyScope,request:PolicyRequest,signal:AbortSignal){return requireLessonPolicy(await request(policyPath(scope),undefined,scope.owner,signal),scope);}
export async function confirmAuthorLessonPolicy(scope:PolicyScope,change:PolicyChange,request:PolicyRequest,current:()=>boolean,readOnly=false):Promise<{policy:AuthorLessonPolicy;confirmed:boolean}|null>{
 if(!current())return null;
 if(!readOnly){try{const receipt=requireLessonPolicy(await request(policyPath(scope),change,scope.owner,AbortSignal.timeout(15000)),scope);if(!current())return null;if(!equalPolicyValues(receipt,change))throw Error("Сохранение не подтверждено.");}
 catch(error){if(!current())return null;const code=(error as {status?:number})?.status;if(code!==undefined&&code>=400&&code<500)throw error;}}
 const policy=await readAuthorLessonPolicy(scope,request,AbortSignal.timeout(10000));
 if(!current())return null;return {policy,confirmed:equalPolicyValues(policy,change)};
}
