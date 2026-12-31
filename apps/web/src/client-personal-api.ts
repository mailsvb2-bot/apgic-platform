import {parseClientPersonalView,upcomingPagePath,upcomingBookingPath,requireUpcomingPage,requireUpcomingBooking,requestPagePath,requireRequestPage, type ClientPersonalPreferences, type ClientPersonalView,type ConfirmedPersonalCheckIn} from "../../../packages/contracts/src/client-personal";

import {PersonalMutationError,saveConfirmedPersonalPreferences,recordConfirmedPersonalCheckIn,type PersonalMutationTransport} from "../../../packages/contracts/src/client-personal-mutations";

export class PersonalAPIError extends Error {
  constructor(public readonly reason: "SESSION"|"UNAVAILABLE"|"INVALID"|"STALE", message: string) {super(message);}
}
async function check(response: Response): Promise<void> {
  if (response.status === 401 || response.status === 403) {
    throw new PersonalAPIError("SESSION", "Нет подтверждённой сессии. Начните с оформления запроса на главной странице.");
  }
  if (!response.ok) throw new PersonalAPIError("UNAVAILABLE","Сейчас не удалось получить данные. Повторите попытку.");
}
export async function loadClientPersonal(cursor = "", signal?: AbortSignal, expectedIdentity?:string): Promise<ClientPersonalView> {
  const query = cursor ? `?history_cursor=${encodeURIComponent(cursor)}` : "";
  const response = await fetch("/v1/client/personal" + query, {
    credentials: "include", cache: "no-store", redirect:"error", headers: {Accept:"application/json",...(expectedIdentity?{"X-Client-Personal-Identity":expectedIdentity}:{})}, signal,
  });
  if(response.status===409&&cursor)throw new PersonalAPIError("STALE","История изменилась. Обновите список с начала.");
  await check(response);
  try { const page=parseClientPersonalView(await response.json());if(expectedIdentity&&page.identity_id!==expectedIdentity)throw new PersonalAPIError("SESSION","Аккаунт изменился. Войдите повторно.");return page; }
  catch(e) {if(e instanceof PersonalAPIError)throw e;throw new PersonalAPIError("INVALID","Сервер вернул некорректную историю."); }
}
const personalMutationTransport:PersonalMutationTransport=async(path,init)=>{
 const response=await fetch(path,{...init,credentials:"include",cache:"no-store"});
 let value:unknown=null;
 if(response.ok){try{value=await response.json();}catch{}}
 return {status:response.status,ok:response.ok,value};
};
function mutationFailure(e:unknown):never{
 if(e instanceof PersonalMutationError){
  if(e.reason==="SESSION")throw new PersonalAPIError("SESSION","Нет подтверждённой сессии. Аккаунт изменился. Обновите кабинет.");
  if(e.reason==="STALE")throw new PersonalAPIError("STALE","Данные уже изменились. Обновите кабинет.");
 }
 throw new PersonalAPIError("UNAVAILABLE","Не удалось подтвердить сохранение. Обновите кабинет перед повторной попыткой.");
}
export async function saveClientPersonalPreferences(identity:string,previous:ClientPersonalPreferences,p:ClientPersonalPreferences):Promise<ClientPersonalPreferences>{
 try{return await saveConfirmedPersonalPreferences(personalMutationTransport,identity,previous,p);}catch(e){mutationFailure(e);}
}
export async function recordPersonalCheckIn(identity:string,input:import("../../../packages/contracts/src/client-personal").ClientPersonalCheckInInput):Promise<ConfirmedPersonalCheckIn>{
 try{return await recordConfirmedPersonalCheckIn(personalMutationTransport,identity,input);}catch(e){mutationFailure(e);}
}

async function upcomingRead(path:string,identity:string,signal?:AbortSignal):Promise<unknown>{
 const r=await fetch(path,{credentials:"include",cache:"no-store",redirect:"error",headers:{Accept:"application/json","X-Client-Personal-Identity":identity},signal});
 if(r.status===409)throw new PersonalAPIError("STALE","Предстоящие записи изменились. Обновите список.");
 await check(r);
 return r.json();
}
export async function loadClientUpcoming(identity:string,after:string,signal?:AbortSignal){
 try{return requireUpcomingPage(await upcomingRead(upcomingPagePath(after),identity,signal),identity,after);}
 catch(e){if((e as {status?:number})?.status===403)throw new PersonalAPIError("SESSION","Нет подтверждённой сессии.");throw e;}
}
export async function loadClientUpcomingBooking(identity:string,id:string,signal?:AbortSignal){
 try{return requireUpcomingBooking(await upcomingRead(upcomingBookingPath(id),identity,signal),identity,id);}
 catch(e){if((e as {status?:number})?.status===403)throw new PersonalAPIError("SESSION","Нет подтверждённой сессии.");throw e;}
}

export async function loadClientRequestPage(identity:string,after:string,signal?:AbortSignal){
 try{return requireRequestPage(await upcomingRead(requestPagePath(after),identity,signal),identity,after);}
 catch(e){if((e as {status?:number})?.status===403)throw new PersonalAPIError("SESSION","Нет подтверждённой сессии.");throw e;}
}
