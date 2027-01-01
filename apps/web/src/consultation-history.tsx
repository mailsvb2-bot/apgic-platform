"use client";

import {useLayoutEffect,useRef,useState} from "react";
import type {ConsultationTimeline as Timeline} from "../../../packages/contracts/src/generated/apgic-v1";
import {consultationTimelineFactLabel,consultationTimelineRecoveryLabel,consultationTimelineMessage,consultationTimelineStateLabel,requireConsultationTimeline} from "../../../packages/contracts/src/consultation-timeline";
import {createConsultationViewAuthority,readBoundedConsultationEvidence} from "../../../packages/contracts/src/consultation-access";

export default function ConsultationHistory({bookingID}:{bookingID:string}) {
  const [timeline,setTimeline]=useState<Timeline|null>(null);
  const [status,setStatus]=useState<"IDLE"|"CHECKING"|"DENIED"|"ABSENT"|"ERROR">("IDLE");
  const authority=useRef(createConsultationViewAuthority()).current;
  useLayoutEffect(()=>{
    const clear=()=>{authority.invalidate();setTimeline(null);setStatus("IDLE");};
    clear();
    const visibility=()=>{if(document.visibilityState!=="visible")clear();};
    window.addEventListener("apgic:client-session-established",clear);
    document.addEventListener("visibilitychange",visibility);
    return()=>{authority.invalidate();window.removeEventListener("apgic:client-session-established",clear);document.removeEventListener("visibilitychange",visibility);};
  },[authority,bookingID]);
  async function refresh(){
    authority.invalidate();const current=authority.capture();
    setTimeline(null);setStatus("CHECKING");
    try{
      const payload=await readBoundedConsultationEvidence(bookingID,signal=>fetch(`/v1/consultations/${encodeURIComponent(bookingID)}/timeline`,{
        credentials:"include",cache:"no-store",headers:{Accept:"application/json"},signal,redirect:"error",
      }),requireConsultationTimeline);
      if(!current())return;
      setTimeline(payload);setStatus("IDLE");
    }catch(error){
      if(!current())return;
      const code=error instanceof Error?error.message:"";
      setStatus(code==="CONSULT_SESSION_REQUIRED"?"DENIED":code==="CONSULT_NOT_FOUND"?"ABSENT":"ERROR");
    }
  }
  return <section id="consultation-history" className="journey-stage" aria-label="Хронология сеанса">
    <h3>История проведения консультации</h3>
    <p>Подтверждённые сервером факты проведения и восстановления связи. Браузер не устанавливает итог самостоятельно.</p>
    <button type="button" disabled={status==="CHECKING"} onClick={()=>void refresh()}>
      {status==="CHECKING"?"Читаем историю…":"Проверить историю сеанса"}
    </button>
    {status==="DENIED"?<p role="alert">Для просмотра истории требуется повторный вход.</p>:null}
    {status==="ABSENT"?<p role="status">Подтверждённой истории медиасеанса пока нет.</p>:null}
    {status==="ERROR"?<p role="alert">Не удалось проверить историю на сервере. Повторите запрос.</p>:null}
    {timeline?<div aria-live="polite">
      <p>Статус сеанса: <strong>{consultationTimelineStateLabel(timeline).consultation}</strong>. Статус записи: {consultationTimelineStateLabel(timeline).booking}.</p>
      {consultationTimelineMessage(timeline)?<p role="alert">{consultationTimelineMessage(timeline)}</p>:null}
      {timeline.facts.length===0?<p>Подтверждённых фактов пока нет.</p>:null}
      <ol>{timeline.facts.map((f,i)=><li key={`${i}-${f.fact_type}-${f.occurred_at}`}>
        {new Date(f.occurred_at).toLocaleString("ru-RU")}: {consultationTimelineFactLabel(f)}
      </li>)}</ol>
      {timeline.recovery.length>0?<div><h4>Решения после сбоев</h4>
        <ul>{timeline.recovery.map((r,i)=><li key={`${i}-${r.decided_at}`}>
          {new Date(r.decided_at).toLocaleString("ru-RU")}: {consultationTimelineRecoveryLabel(r)}
        </li>)}</ul></div>:null}
    </div>:null}
  </section>;
}
