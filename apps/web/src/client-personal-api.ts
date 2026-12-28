import {parseClientPersonalView, type ClientPersonalPreferences, type ClientPersonalView} from "../../../packages/contracts/src/client-personal";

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
export async function loadClientPersonal(cursor = "", signal?: AbortSignal): Promise<ClientPersonalView> {
  const query = cursor ? `?history_cursor=${encodeURIComponent(cursor)}` : "";
  const response = await fetch("/v1/client/personal" + query, {
    credentials: "include", cache: "no-store", headers: {Accept:"application/json"}, signal,
  });
  await check(response);
  try { return parseClientPersonalView(await response.json()); }
  catch { throw new PersonalAPIError("INVALID","Сервер вернул некорректную историю."); }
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
export async function recordPersonalCheckIn(identity:string,input:import("../../../packages/contracts/src/client-personal").ClientPersonalCheckInInput):Promise<void>{
 try{await recordConfirmedPersonalCheckIn(personalMutationTransport,identity,input);}catch(e){mutationFailure(e);}
}
