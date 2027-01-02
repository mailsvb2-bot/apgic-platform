"use client";
import {useEffect,useRef,useState} from "react";
import {readReservations,readReservationPage,beginReservationWithdrawal,confirmReservationWithdrawal,withdrawalDefinitivelyRejected,reservationLine,type ReservationWithdrawal,type ReservationWithdrawalAttempt,type ReservationRequest} from "../../../packages/contracts/src/reservation-withdrawal";
export default function ReservationWithdrawalPanel({holdID,expectedIdentity,onChanged,onMutationStart,disabled=false}:{holdID?:string;expectedIdentity?:string;onChanged?:(item:ReservationWithdrawal)=>void;onMutationStart?:()=> ((unresolved:boolean)=>void)|null;disabled?:boolean}){
 const [rows,setRows]=useState<ReservationWithdrawal[]|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState(""),[next,setNext]=useState(""),[incomplete,setIncomplete]=useState(false);
 const generation=useRef(0),lock=useRef(false),pending=useRef<ReservationWithdrawalAttempt|null>(null);
 const [awaiting,setAwaiting]=useState(false);
 const setAttempt=(value:ReservationWithdrawalAttempt|null)=>{pending.current=value;setAwaiting(!!value)};
 useEffect(()=>{const clear=(scopeChanged=false)=>{
   // A focus/visibility change is not a new identity or a completed mutation.
   // Keep the exact owner attempt fenced until its request settles.
   if(!scopeChanged&&lock.current&&pending.current){setRows(null);setNext("");setIncomplete(false);return}
   generation.current++;lock.current=false;if(scopeChanged)setAttempt(null);setRows(null);setNext("");setIncomplete(false);setBusy(false);setError(pending.current?"Снятие резерва не подтверждено. Проверьте то же действие без повторной отправки.":"")};
  const reset=()=>clear(true),conceal=()=>clear();
  reset();window.addEventListener("apgic:client-session-established",reset);window.addEventListener("pagehide",reset);window.addEventListener("focus",conceal);
  const visibility=()=>{if(document.visibilityState!=="visible")conceal()};document.addEventListener("visibilitychange",visibility);
  return()=>{generation.current++;window.removeEventListener("apgic:client-session-established",reset);window.removeEventListener("pagehide",reset);window.removeEventListener("focus",conceal);document.removeEventListener("visibilitychange",visibility)};
 },[holdID,expectedIdentity]);
 const run=async(item?:ReservationWithdrawal,after?:string,recover=false,abandon=false)=>{
  if(disabled||lock.current||document.visibilityState!=="visible")return;
  const previous=pending.current;
  if((recover||abandon)?!previous:!!previous)return;
  const mutation=item||recover||abandon;
  const settled=mutation&&onMutationStart?onMutationStart():undefined;
  if(mutation&&onMutationStart&&!settled)return;
  if(abandon)setAttempt(null);
  if(item)setAttempt({known:item});
  lock.current=true;setBusy(true);setError("");setRows(null);setNext("");setIncomplete(false);
  const epoch=generation.current,current=()=>epoch===generation.current;
  const request:ReservationRequest=async(path,init)=>{
   if(!current())throw Error("SESSION_CHANGED");const controller=new AbortController();let timeout:ReturnType<typeof setTimeout>|undefined;
   const headers=new Headers(init?.headers);if(expectedIdentity)headers.set("X-Reservation-Identity",expectedIdentity);
   try{return await Promise.race([(async()=>{const r=await fetch(path,{...init,headers,credentials:"include",cache:"no-store",redirect:"error",signal:controller.signal});const value=r.ok?await r.json():null;if(!current()||controller.signal.aborted)throw Error("SESSION_CHANGED");return {ok:r.ok,status:r.status,value};})(),new Promise<never>((_,reject)=>{timeout=setTimeout(()=>{controller.abort();reject(Error("RESERVATION_TIMEOUT"));},8000);})]);}finally{if(timeout!==undefined)clearTimeout(timeout);}
  };
  try{
   if(item||recover){
    const attempt=item?await beginReservationWithdrawal(request,item,current):previous!;
    if(!current())return;setAttempt(attempt);
    const result=await confirmReservationWithdrawal(request,attempt,current);
    if(!current())return;setAttempt(null);if(document.visibilityState==="visible")setRows([result]);onChanged?.(result);
   }
   else if(holdID){const fresh=await readReservations(request,holdID,expectedIdentity);if(current())setRows(fresh)}
   else{const page=await readReservationPage(request,expectedIdentity,after);if(current()){setRows(page.items);setNext(page.nextCursor);setIncomplete(!page.complete&&!page.nextCursor)}}
  }catch(cause){if(current()){
   if(item&&withdrawalDefinitivelyRejected(cause))setAttempt(null);
   setError(pending.current?"Снятие резерва не подтверждено. Проверьте то же действие без повторной отправки.":"Не удалось подтвердить состояние. Проверьте резерв заново.");
  }}
  finally{if(current()){lock.current=false;setBusy(false)}settled?.(current()&&pending.current!==null)}
 };
 return <section aria-label="Управление резервом консультации"><h3>{holdID?"Управление резервом":"Мои резервы консультаций"}</h3>
  {(!awaiting||busy)?<button type="button" disabled={disabled||busy||awaiting} onClick={()=>void run()}>{busy?"Проверяем…":"Проверить резервы"}</button>:<>
   <button type="button" disabled={disabled||busy} onClick={()=>void run(undefined,undefined,true)}>Проверить то же снятие резерва</button>
   <button type="button" disabled={disabled||busy} onClick={()=>void run(undefined,undefined,false,true)}>Вернуться к текущим резервам без повтора</button>
  </>}
  {rows?.length===0&&<p>Нет доступных резервов.</p>}
  {rows?.map(r=><div key={r.hold_id}><p>{new Date(r.starts_at).toLocaleString("ru-RU")}</p><p role="status">{reservationLine(r)}</p>
   {r.can_withdraw&&<button type="button" disabled={disabled||busy} onClick={()=>void run(r)}>Снять неоплаченный резерв</button>}
   {!holdID&&(r.can_withdraw||r.state==="PENDING_PAYMENT"&&Date.parse(r.expires_at)>Date.now())&&<p><a href={"/?resume_hold="+encodeURIComponent(r.hold_id)}>Проверить и продолжить оформление</a></p>}
  </div>)}
  {next&&<button type="button" disabled={disabled||busy} onClick={()=>void run(undefined,next)}>Следующие резервы</button>}
  {incomplete&&<p role="status">Показана только первая часть резервов. Обновите приложение после обновления сервера.</p>}
  {error&&<p role="alert">{error}</p>}
 </section>
}
