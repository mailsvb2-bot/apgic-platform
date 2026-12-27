"use client";
import {useCallback,useEffect,useRef,useState} from "react";
import {readBookingReportJourney,availableReportKinds,reportKindLabel,reportReceiptLabel,type ReportKind,type ReportRole,type BookingServiceReportView} from "../../../packages/contracts/src/booking-service-report";
export default function BookingServiceReport({bookingID,role="CLIENT"}:{bookingID:string;role?:ReportRole}){
 const [kind,setKind]=useState<ReportKind>(role==="SPECIALIST"?"TECHNICAL_FAILURE":"COMPLAINT"),[view,setView]=useState<BookingServiceReportView|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const kindRef=useRef<ReportKind>(role==="SPECIALIST"?"TECHNICAL_FAILURE":"COMPLAINT"),identity=useRef<string|undefined>(undefined),active=useRef<AbortController|null>(null),open=useRef(false),timer=useRef<ReturnType<typeof setTimeout>|null>(null);
 const clear=useCallback(()=>{active.current?.abort();active.current=null;if(timer.current!==null){clearTimeout(timer.current);timer.current=null}setView(null);setBusy(false)},[]);
 const load=useCallback(async(submit?:ReportKind)=>{
  const expected=identity.current;
  if(submit&&!expected)return;
  clear();setError("");setBusy(true);open.current=true;
  const controller=new AbortController();active.current=controller;
  const current=()=>active.current===controller&&!controller.signal.aborted;
  const timeout=setTimeout(()=>controller.abort(),8000);
  try{
   const fresh=await readBookingReportJourney(bookingID,submit,async(path,init)=>{
    if(!current())throw Error("SESSION_CHANGED");
    const response=await fetch(path,{...init,credentials:"include",cache:"no-store",signal:controller.signal});
    const value=response.ok?await response.json():null;
    if(!current())throw Error("SESSION_CHANGED");
    return {ok:response.ok,status:response.status,value};
   },expected,role);
   if(!current())return;identity.current=fresh.identity_id;setView(fresh);if(!availableReportKinds(fresh).includes(kindRef.current)){const first=availableReportKinds(fresh)[0];if(first){setKind(first);kindRef.current=first;}}
   timer.current=setTimeout(()=>{clear();if(open.current&&document.visibilityState==="visible")void load()},5000);
  }catch{if(active.current===controller)setError("Не удалось подтвердить обращение. Сначала проверьте статус обращения.");}
  finally{clearTimeout(timeout);if(active.current===controller){active.current=null;setBusy(false)}}
 },[bookingID,clear,role]);
 useEffect(()=>{
  open.current=false;identity.current=undefined;clear();setError("");
  const refresh=()=>{clear();if(open.current&&document.visibilityState==="visible")void load()};
  const reset=()=>{open.current=false;identity.current=undefined;clear();setError("")};
  document.addEventListener("visibilitychange",refresh);window.addEventListener("focus",refresh);window.addEventListener("pagehide",reset);window.addEventListener("apgic:client-session-established",reset);
  return()=>{document.removeEventListener("visibilitychange",refresh);window.removeEventListener("focus",refresh);window.removeEventListener("pagehide",reset);window.removeEventListener("apgic:client-session-established",reset);clear()};
 },[clear,load]);
 return <section id="booking-service-report" aria-label="Обращение по записи"><h3>Сообщить о проблеме</h3>
  <p>{role==="SPECIALIST"?"Ваш собственный запрос разбора технического сбоя. Он не оформляет перенос или возврат и не открывает обращения клиента.":"Обращение не является автоматически подтверждённым нарушением. Разбор технического сбоя не оформляет перенос или возврат. При непосредственной угрозе обращайтесь в местные экстренные службы."}</p>
  <button type="button" disabled={busy} onClick={()=>void load()}>Проверить обращения</button>
  {view&&<><ul>{view.reports.map(r=><li key={r.id}><strong>{reportKindLabel[r.kind]}</strong><p role="status">{reportReceiptLabel(r)}</p><p>Номер обращения: {r.id}</p></li>)}</ul>
   {view.reports.length===0&&<p>Обращений пока нет.</p>}
   {availableReportKinds(view).length>0?<><label>Тип обращения <select value={kind} onChange={e=>{kindRef.current=e.target.value as ReportKind;setKind(kindRef.current)}} disabled={busy}>{availableReportKinds(view).map(k=><option key={k} value={k}>{reportKindLabel[k]}</option>)}</select></label>
   <button type="button" disabled={busy||view.reports.some(r=>r.kind===kind)} onClick={()=>void load(kind)}>Зарегистрировать обращение</button></>:<p>Подтверждённого технического сбоя нет.</p>}
  </>}
  {busy&&<p role="status">Проверяем…</p>}{error&&<p role="alert">{error}</p>}
 </section>
}
