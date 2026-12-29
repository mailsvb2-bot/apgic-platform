"use client";
import {useEffect,useRef,useState} from "react";
import {readReservations,readReservationPage,withdrawReservation,reservationLine,type ReservationWithdrawal,type ReservationRequest} from "../../../packages/contracts/src/reservation-withdrawal";
export default function ReservationWithdrawalPanel({holdID,expectedIdentity,onChanged,disabled=false}:{holdID?:string;expectedIdentity?:string;onChanged?:(item:ReservationWithdrawal)=>void;disabled?:boolean}){
 const [rows,setRows]=useState<ReservationWithdrawal[]|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState(""),[next,setNext]=useState(""),[incomplete,setIncomplete]=useState(false);
 const generation=useRef(0),lock=useRef(false);
 useEffect(()=>{const clear=()=>{generation.current++;lock.current=false;setRows(null);setNext("");setIncomplete(false);setBusy(false);setError("")};
  clear();window.addEventListener("apgic:client-session-established",clear);window.addEventListener("pagehide",clear);window.addEventListener("focus",clear);
  const visibility=()=>{if(document.visibilityState!=="visible")clear()};document.addEventListener("visibilitychange",visibility);
  return()=>{generation.current++;window.removeEventListener("apgic:client-session-established",clear);window.removeEventListener("pagehide",clear);window.removeEventListener("focus",clear);document.removeEventListener("visibilitychange",visibility)};
 },[holdID,expectedIdentity]);
 const run=async(item?:ReservationWithdrawal,after?:string)=>{
  if(disabled||lock.current)return;lock.current=true;setBusy(true);setError("");setRows(null);setNext("");setIncomplete(false);
  const epoch=generation.current,current=()=>epoch===generation.current;
  const controller=new AbortController(),timeout=setTimeout(()=>controller.abort(),8000);
  const request:ReservationRequest=async(path,init)=>{if(!current())throw Error("SESSION_CHANGED");const r=await fetch(path,{...init,credentials:"include",cache:"no-store",signal:controller.signal});const value=r.ok?await r.json():null;if(!current())throw Error("SESSION_CHANGED");return {ok:r.ok,status:r.status,value}};
  try{
   if(item){const result=await withdrawReservation(request,item);if(!current())return;setRows([result]);onChanged?.(result);}
   else if(holdID){const fresh=await readReservations(request,holdID,expectedIdentity);if(current())setRows(fresh)}
   else{const page=await readReservationPage(request,expectedIdentity,after);if(current()){setRows(page.items);setNext(page.nextCursor);setIncomplete(!page.complete&&!page.nextCursor)}}
  }catch{if(current())setError("Не удалось подтвердить состояние. Проверьте резерв заново.")}
  finally{clearTimeout(timeout);if(current()){lock.current=false;setBusy(false)}}
 };
 return <section aria-label="Управление резервом консультации"><h3>{holdID?"Управление резервом":"Мои резервы консультаций"}</h3>
  <button type="button" disabled={disabled||busy} onClick={()=>void run()}>{busy?"Проверяем…":"Проверить резервы"}</button>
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
