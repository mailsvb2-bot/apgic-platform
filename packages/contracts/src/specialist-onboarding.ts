// The specialist Store remains authoritative. The browser only binds a signed
// owner, submits one command, then verifies a new current canonical snapshot.
export const SPECIALIST_ONBOARDING_IDENTITY = "X-Specialist-Onboarding-Identity";
export const SPECIALIST_ONBOARDING_PROTOCOL = "X-Specialist-Onboarding-Protocol";
export type SpecialistProfile = {id:string;identity_id:string;display_name:string;profession_code:string;profile_complete:boolean;review_state:string;capabilities:{topic_id:string;evidence_state:string;verification_state:string;evidence_refs:string[]}[];evidence:{id:string;topic_id:string;kind:string;reference:string;state:string}[];published_topics:string[]};
export type OnboardingScope={identity:string|null;profile:SpecialistProfile|null};
export type OnboardingAction= {kind:"profile";name:string;profession:string}|{kind:"capability";topic:string}|{kind:"evidence";topic:string;evidenceKind:string;reference:string}|{kind:"publish"|"unpublish";topic:string};
export type OnboardingRequest=(path:string,init?:RequestInit)=>Promise<Response>;
const profilePath="/v1/specialist/profile/confirmed-owner";
const text=(x:unknown):x is string=>typeof x==="string"&&x.length>0;
function profileFrom(value:unknown,owner:string):SpecialistProfile{
 const p=value as SpecialistProfile;
 if(!p||p.identity_id!==owner||!text(p.id)||!text(p.display_name)||!text(p.profession_code)||typeof p.profile_complete!=="boolean"||!text(p.review_state)||!Array.isArray(p.capabilities)||!p.capabilities.every(c=>c&&text(c.topic_id)&&text(c.evidence_state)&&text(c.verification_state)&&Array.isArray(c.evidence_refs)&&c.evidence_refs.every(text))||!Array.isArray(p.evidence)||!p.evidence.every(e=>e&&text(e.id)&&text(e.topic_id)&&text(e.kind)&&text(e.reference)&&text(e.state))||!Array.isArray(p.published_topics)||!p.published_topics.every(text))throw Error("Профиль специалиста не подтверждён.");
 return p;
}
export function onboardingOwnerChanged(error:unknown):boolean{return [401,403].includes((error as {status?:number}|null)?.status??0)}
const failure=(message:string,status?:number)=>Object.assign(Error(message),{status});
function requireCurrent(current:()=>boolean){if(!current())throw failure("Сессия специалиста изменилась.",403)}
function protocol(response:Response){if(response.headers.get(SPECIALIST_ONBOARDING_PROTOCOL)!=="1")throw Error("Сервер пока не подтверждает защищённый профиль. Обновите позже.")}
export async function readOnboarding(request:OnboardingRequest,expected?:string):Promise<OnboardingScope>{
 const r=await request(profilePath,{headers:expected?{[SPECIALIST_ONBOARDING_IDENTITY]:expected}:undefined});protocol(r);
 const owner=r.headers.get(SPECIALIST_ONBOARDING_IDENTITY),body=await r.json();
 if(r.status===401&&!expected&&owner===null&&body?.code==="CLIENT_SESSION_REQUIRED")return {identity:null,profile:null};
 if(r.status===401||r.status===403)throw failure("Сессия специалиста изменилась.",r.status);
 if(!r.ok&&!(r.status===404&&body?.code==="SPECIALIST_PROFILE_NOT_FOUND"))throw failure("Профиль не подтверждён сервером.",r.status);
 if(!text(owner)||(expected&&owner!==expected))throw failure("Сессия специалиста изменилась.",403);
 if(r.status===404)return {identity:owner,profile:null};
 return {identity:owner,profile:profileFrom(body,owner)};
}
export async function beginOnboardingSession(request:OnboardingRequest,current:()=>boolean):Promise<OnboardingScope>{
 requireCurrent(current);const r=await request("/v1/specialist/profile/session",{method:"POST"});requireCurrent(current);protocol(r);
 if(!r.ok)throw failure("Не удалось подтвердить сессию.",r.status);
 const owner=r.headers.get(SPECIALIST_ONBOARDING_IDENTITY),body=await r.json();
 if(!text(owner)||body?.identity_id!==owner||body.session_ready!==true)throw Error("Сессия не подтверждена сервером.");
 const scope=await readOnboarding(request,owner);requireCurrent(current);
 if(scope.profile)throw failure("Профиль уже существует. Обновите кабинет.",403);
 return scope;
}
export function onboardingActionMatches(p:SpecialistProfile,action:OnboardingAction):boolean{
 switch(action.kind){
  case "profile":return p.display_name===action.name.trim()&&p.profession_code===action.profession.trim().toUpperCase()&&p.profile_complete;
  case "capability":return p.capabilities.some(c=>c.topic_id===action.topic);
  case "evidence":return p.evidence.some(e=>e.topic_id===action.topic&&e.kind===action.evidenceKind.trim().toUpperCase()&&e.reference===action.reference.trim());
  case "publish":return p.published_topics.includes(action.topic);
  case "unpublish":return !p.published_topics.includes(action.topic);
 }
}
export async function confirmOnboarding(request:OnboardingRequest,owner:string,action:OnboardingAction,path:string,init:RequestInit,current:()=>boolean){
 requireCurrent(current);const headers=new Headers(init.headers);headers.set(SPECIALIST_ONBOARDING_IDENTITY,owner);let acknowledged=false;
 try{
  const r=await request(path,{...init,headers});requireCurrent(current);
  if(r.status>=400&&r.status<500){const b=await r.json().catch(()=>({}));if(action.kind==="publish"&&r.status===409&&b?.allowed===false&&Array.isArray(b.reason_codes))throw failure("Публикация пока заблокирована: "+b.reason_codes.join(", ")+".",409);throw failure(b?.message_safe||"Действие отклонено сервером.",r.status);}
  if(r.ok){const b=await r.json().catch(()=>null);acknowledged=action.kind==="publish"||action.kind==="unpublish"?b?.allowed===true&&Array.isArray(b.published_topics):(()=>{try{return onboardingActionMatches(profileFrom(b,owner),action)}catch{return false}})();}
 }catch(error){requireCurrent(current);if(typeof (error as {status?:unknown})?.status==="number"&&(error as {status:number}).status>=400&&(error as {status:number}).status<500)throw error;}
 requireCurrent(current);const scope=await readOnboarding(request,owner);requireCurrent(current);
 if(!scope.profile||!onboardingActionMatches(scope.profile,action))throw Error("Данные не подтверждены сервером. Обновите профиль перед повтором.");
 return {scope,acknowledged};
}
