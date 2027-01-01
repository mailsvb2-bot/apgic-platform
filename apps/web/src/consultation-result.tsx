"use client";

import { useLayoutEffect, useRef, useState } from "react";
import { createConsultationViewAuthority,readBoundedConsultationEvidence,requireProviderConsultationResult } from "../../../packages/contracts/src/consultation-access";
import VerifiedSpecialistFeedbackView from "./verified-specialist-feedback";
import type { ConsultationResult } from "../../../packages/contracts/src/generated/apgic-v1";

// Read-only projection of the canonical PostgreSQL consultation. This component
// never creates provider facts, payment capture, or a local completion state.
const STATE_LABELS: Record<ConsultationResult["state"], string> = {
  SCHEDULED: "Запланирована",
  READY: "Участники готовы",
  IN_PROGRESS: "Идёт",
  RECOVERING: "Восстанавливается после сбоя",
  TECHNICAL_FAILURE: "Технический сбой",
  COMPLETED: "Завершена",
};

export default function ConsultationResultView({ bookingID,audience="CLIENT" }: { bookingID:string;audience?:"CLIENT"|"SPECIALIST" }) {
  const [result, setResult] = useState<ConsultationResult | null>(null);
  const [state, setState] = useState<"IDLE" | "LOADING" | "READY" | "NOT_FOUND" | "DENIED" | "ERROR">("IDLE");
  const authority=useRef(createConsultationViewAuthority()).current;
  useLayoutEffect(() => {
    const clear=()=>{authority.invalidate();setResult(null);setState("IDLE");};
    clear();
    const visibility=()=>{if(document.visibilityState!=="visible")clear();};
    window.addEventListener("apgic:client-session-established",clear);
    document.addEventListener("visibilitychange",visibility);
    return () => {authority.invalidate();window.removeEventListener("apgic:client-session-established",clear);document.removeEventListener("visibilitychange",visibility);};
  }, [bookingID,audience,authority]);

  async function readResult() {
    authority.invalidate();const current=authority.capture();
    setState("LOADING");setResult(null);
    try {
      const payload=await readBoundedConsultationEvidence(bookingID,signal=>fetch(`/v1/consultations/${encodeURIComponent(bookingID)}/result`,{
        credentials:"include",cache:"no-store",headers:{Accept:"application/json"},signal,redirect:"error",
      }),requireProviderConsultationResult);
      if(!current())return;
      setResult(payload);setState("READY");
    }catch(error){
      if(!current())return;
      const code=error instanceof Error?error.message:"";
      setState(code==="CONSULT_SESSION_REQUIRED"?"DENIED":code==="CONSULT_NOT_FOUND"?"NOT_FOUND":"ERROR");
    }
  }


  return (
    <section className="journey-stage" aria-label="Результат консультации">
      <h3>Результат консультации</h3>
      <p>Проверяется по сохранённым фактам провайдера. Статус не зависит от данных браузера.</p>
      <button type="button" onClick={() => void readResult()} disabled={state === "LOADING"}>
        {state === "LOADING" ? "Проверяем результат…" : "Проверить результат консультации"}
      </button>
      {state === "NOT_FOUND" ? <p role="status">Результат ещё не зарегистрирован. Проверьте позже.</p> : null}
      {state === "DENIED" ? <p role="alert">Нет подтверждённого доступа к результату. Повторно войдите в свою сессию.</p> : null}
      {state === "ERROR" ? <p role="alert">Не удалось подтвердить результат на сервере. Повторите проверку.</p> : null}
      {state === "READY" && result ? (
        <div role="status">
          <p>Состояние консультации: {STATE_LABELS[result.state]}.</p>
          {result.state === "COMPLETED" ? (
            <>
              <p>Подтверждение провайдера: {result.completion_evidence_ref}.</p>
              <p>Консультация завершена по подтверждённому событию провайдера.</p>
              {audience==="SPECIALIST"?<p><a href="#consultation-history">Посмотреть хронологию этой консультации</a></p>:<>
                <p><a href="/personal#personal-history">Посмотреть консультацию в истории личного кабинета</a></p>
                <VerifiedSpecialistFeedbackView key={bookingID} bookingID={bookingID}/>
              </>}
            </>
          ) : (
            <p>Завершение консультации пока не подтверждено.</p>
          )}
        </div>
      ) : null}
    </section>
  );
}
