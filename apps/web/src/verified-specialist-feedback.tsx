"use client";
import {useCallback,useLayoutEffect,useRef,useState} from "react";
import {readVerifiedFeedback,submitVerifiedFeedback,verifiedFeedbackStates,type FeedbackRequest} from "../../../packages/contracts/src/verified-specialist-feedback";
import type {VerifiedFeedbackView} from "../../../packages/contracts/src/generated/apgic-v1";

const request:FeedbackRequest=async(path,method,identity,body)=>{
 const response=await fetch(path,{method,credentials:"include",cache:"no-store",headers:{Accept:"application/json",...(identity?{"X-Feedback-Identity":identity}:{}),...(body?{"Content-Type":"application/json"}:{})},...(body?{body}:{})});
 return {status:response.status,ok:response.ok,value:response.ok?await response.json().catch(()=>null):null};
};

export default function VerifiedSpecialistFeedbackView({bookingID}:{bookingID:string}){
 const [view,setView]=useState<VerifiedFeedbackView|null>(null),[rating,setRating]=useState(0),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const generation=useRef(0),locked=useRef(false),timer=useRef<ReturnType<typeof setTimeout>|null>(null);
 const clear=useCallback(()=>{generation.current++;locked.current=false;setView(null);setBusy(false);setRating(0);if(timer.current!==null){clearTimeout(timer.current);timer.current=null;}},[]);
 const fail=useCallback((cause:unknown)=>{
  const code=cause instanceof Error?cause.message:"";
  if(code==="FEEDBACK_NOT_AVAILABLE"){setError("");return;}
  if(code==="FEEDBACK_SESSION_LOST"){setError("Учётная запись изменилась. Войдите снова.");return;}
  setError("Не удалось подтвердить сохранённую оценку. Проверьте её перед новой отправкой.");
 },[]);
 const load=useCallback(async()=>{
  clear();setError("");setBusy(true);locked.current=true;
  const epoch=generation.current,current=()=>epoch===generation.current;
  try{const fresh=await readVerifiedFeedback(request,bookingID,current);
   if(current()){setView(fresh);if(fresh.feedback)timer.current=setTimeout(()=>{if(document.visibilityState==="visible")void load();else clear();},5000);}
  }catch(cause){if(current())fail(cause);}
  finally{if(current()){locked.current=false;setBusy(false);}}
 },[bookingID,clear,fail]);
 useLayoutEffect(()=>{
  void load();
  const changed=()=>{clear();setError("");if(document.visibilityState==="visible")void load();};
  document.addEventListener("visibilitychange",changed);
  window.addEventListener("apgic:client-session-established",changed);
  return()=>{document.removeEventListener("visibilitychange",changed);window.removeEventListener("apgic:client-session-established",changed);generation.current++;locked.current=false;if(timer.current!==null)clearTimeout(timer.current);};
 },[clear,load]);
 async function submit(){
  if(!view||!view.eligible||view.feedback||locked.current||!rating)return;
  locked.current=true;setBusy(true);setError("");if(timer.current!==null)clearTimeout(timer.current);
  const epoch=generation.current,current=()=>epoch===generation.current;
  try{const fresh=await submitVerifiedFeedback(request,view,rating,current);if(current()){setView(fresh);setRating(0);timer.current=setTimeout(()=>{if(document.visibilityState==="visible")void load();else clear();},5000);}}
  catch(cause){if(current()){setView(null);setRating(0);fail(cause);}}
  finally{if(current()){locked.current=false;setBusy(false);}}
 }
 if(!view&&!busy&&!error)return null;
 return <section aria-label="Оценка завершённой консультации">
  <h4>Оценка специалиста для рейтинга</h4>
  <p>Это оценка консультации для рейтинга. Личный отклик о состоянии сохраняется отдельно.</p>
  <button type="button" disabled={busy} onClick={()=>void load()}>{busy?"Проверяем оценку…":"Проверить мою оценку"}</button>
  {error&&<p role="alert">{error}</p>}
  {view?.feedback?<><p>Ваша сохранённая оценка: {view.feedback.rating} из 5.</p><p role="status">{verifiedFeedbackStates[view.feedback.state]}</p></>:null}
  {view&&!view.feedback&&view.eligible?<>
    <label htmlFor={"verified-feedback-"+bookingID}>Оцените проведённую консультацию</label>
    <select id={"verified-feedback-"+bookingID} value={rating} disabled={busy} onChange={event=>setRating(Number(event.target.value))}>
      <option value={0}>Выберите оценку</option>{[1,2,3,4,5].map(value=><option key={value} value={value}>{value} из 5</option>)}
    </select>
    <button type="button" disabled={busy||rating===0} onClick={()=>void submit()}>Отправить подтверждённую оценку</button>
  </>:null}
  {view&&!view.feedback&&!view.eligible?<p>Оценить можно только собственную завершённую консультацию после её окончания.</p>:null}
 </section>;
}
