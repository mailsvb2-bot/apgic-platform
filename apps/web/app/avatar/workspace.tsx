"use client";

import { useEffect, useRef, useState } from "react";
import {requirePersonaAdmission,personaPackageHeaders,type PersonaAdmission} from "../../../../packages/contracts/src/persona-package-admission";

type Persona = { id: string; label: string; language: string; supports_video: boolean; supports_voice: boolean; supports_text: boolean };
type Catalog = { available: boolean; personas: Persona[]; admission?:PersonaAdmission };
type Session = { session_id: string; persona_id: string; language: string; state: string; mode: string; safety_state: string };
type Transport = { launch_url: string; mode: string; expires_at: string };
type Entry = { side: "user" | "assistant"; text: string };
type Recognizer = { lang: string; onresult: ((event: { results: ArrayLike<ArrayLike<{ transcript: string }>> }) => void) | null; onerror: (() => void) | null; start: () => void; stop: () => void };
type SpeechWindow = Window & { SpeechRecognition?: new () => Recognizer; webkitSpeechRecognition?: new () => Recognizer };
const safetyNotice = "При непосредственной опасности обратитесь в местные экстренные службы или к человеку рядом. Экстренная помощь не требует покупки ИИ-сессии.";

export function AvatarWorkspace() {
 const [catalog,setCatalog] = useState<Catalog | null>(null);
 const [personaId,setPersonaId] = useState("");
 const [mode,setMode] = useState("TEXT");
 const [purpose,setPurpose] = useState("LISTEN");
 const [style,setStyle] = useState("CALM");
 const [busy,setBusy] = useState(false);
 const [session,setSession] = useState<Session | null>(null);
 const [transport,setTransport] = useState<Transport | null>(null);
 const [messages,setMessages] = useState<Entry[]>([]);
 const [draft,setDraft] = useState("");
 const [notice,setNotice] = useState("");
 const [voiceAvailable,setVoiceAvailable] = useState(false);
 const recognition = useRef<Recognizer | null>(null);
 const sending = useRef(false);
 const ownerEpoch=useRef(0);
 const [refresh,setRefresh]=useState(0);
 const [attempt,setAttempt]=useState<{key:string;body:string;admission:PersonaAdmission}|null>(null);
 const starting=useRef(false);
 const [statusPending,setStatusPending]=useState(true);
 useEffect(() => {
  let active=true;
  setStatusPending(true);
  fetch("/v1/personas",{cache:"no-store",credentials:"same-origin"}).then(async response => {
   if(!response.ok) throw Error("Не удалось получить каталог");
   return response.json() as Promise<Catalog>;
  }).then(async data => {
   if(!active) return;
   if(data.available)data.admission=requirePersonaAdmission(data.admission);
   setCatalog(data);
   const first=data.personas[0];
   if(first){setPersonaId(first.id);setMode(first.supports_text ? "TEXT" : first.supports_voice ? "VOICE" : "VIDEO");}
   // Owner-scoped current readback follows catalog; start waits for its result.
   if(data.admission?.package_required&&!data.admission.identity_id)return null;
   const headers:Record<string,string>={};
   if(data.admission?.identity_id)headers["X-Persona-Package-Identity"]=data.admission.identity_id;
   return fetch("/v1/avatar-sessions/current",{credentials:"same-origin",cache:"no-store",headers})
   .then(async response=>{
    if(response.status===401)return null; // no existing cookie, not a failure
    if(!response.ok)throw Error("Статус предыдущего разговора пока не подтверждён.");
    return response.json();
   })
  }).then(data=>{
    if(!active||!data)return;
    if(data.session?.state==="ACTIVE"){
     const resumed=data.session as Session;
     setSession(resumed);setPersonaId(resumed.persona_id);setMode(resumed.mode);
     setTransport({launch_url:"",mode:resumed.mode,expires_at:""});
     setMessages([]);setNotice("Соединение восстановлено. Переписка до перезагрузки не хранится на устройстве.");
    }else if(data.reason_code==="PERSONA_PROVIDER_SESSION_LOST"){
     setNotice("Провайдер перезапущен: старый разговор завершён. Можно начать новый.");
    }else if(data.reason_code==="PERSONA_PROVIDER_CLOSE_UNCERTAIN"){
     setNotice("Доступ к прежней сессии закрыт, но удаление у провайдера не подтверждено.");
    }
   })
   .catch(error=>{if(active){setCatalog(null);setNotice(error instanceof Error?error.message:"Не удалось проверить прошлый разговор.");}})
   .finally(()=>{if(active)setStatusPending(false);});
  if(typeof window!=="undefined"){const w=window as SpeechWindow;setVoiceAvailable(Boolean(w.SpeechRecognition||w.webkitSpeechRecognition));}
  const switched=()=>{active=false;ownerEpoch.current++;starting.current=false;sending.current=false;setAttempt(null);setBusy(false);setSession(null);setCatalog(null);setNotice("");clearPrivate();setRefresh(x=>x+1);};
  window.addEventListener("apgic:client-session-established",switched);
  return ()=>{active=false;window.removeEventListener("apgic:client-session-established",switched);ownerEpoch.current++;recognition.current?.stop();if(typeof window!=="undefined"&&"speechSynthesis" in window)window.speechSynthesis.cancel();};
 },[refresh]);
 const selected=catalog?.personas.find(p=>p.id===personaId);
 const clearPrivate = () => {
  recognition.current?.stop();recognition.current=null;
  if("speechSynthesis" in window)window.speechSynthesis.cancel();
  setMessages([]);setDraft("");setTransport(null);
 };
 async function start() {
  if(!selected||busy||statusPending||starting.current||!catalog?.admission)return;
  const admission=catalog.admission;
  if(admission.package_required&&(!admission.identity_id||(!attempt&&admission.available_units<1)))return;
  starting.current=true;const epoch=ownerEpoch.current;
  setBusy(true);setNotice("");
  try {
   const request={persona_id:personaId,session_purpose:purpose,mode,language:selected.language,style,privacy_mode:"PRIVATE_EPHEMERAL"};
   const pending=attempt??{key:crypto.randomUUID(),body:JSON.stringify(request),admission};
   if(admission.package_required)setAttempt(pending);
   const response=await fetch("/v1/avatar-sessions",{method:"POST",headers:{"Content-Type":"application/json","Idempotency-Key":pending.key,...personaPackageHeaders(pending.admission)},body:pending.body,credentials:"same-origin",cache:"no-store"});
   const data=await response.json();
   if(epoch!==ownerEpoch.current)return;
   if(!response.ok){if(data.code==="PERSONA_START_CLOSED"||data.code==="PERSONA_PACKAGE_CONTEXT_CHANGED"||data.code==="PERSONA_OTHER_START_PENDING"){setAttempt(null);if(admission.package_required){setCatalog(null);setRefresh(x=>x+1);}}throw Error(data.message_safe||"PersonaProvider недоступен");}
   if(data.session?.state!=="ACTIVE")throw Error("Провайдер не подтвердил активный разговор");
   if(admission.package_required&&(data.transport?.mode!=="TEXT"||data.transport?.launch_url))throw Error("PERSONA_TRANSPORT_INVALID");
   setAttempt(null);setSession(data.session as Session);setTransport(data.transport as Transport);
   setMessages([]);
   setNotice(data.transport?.mode!==mode?"Выбран доступный режим вместо запрошенного.":"Сессия подключена. Можно разговаривать.");
  }catch(error){if(epoch===ownerEpoch.current)setNotice(error instanceof Error?error.message:"ИИ-персонаж недоступен");}
  finally{if(epoch===ownerEpoch.current){starting.current=false;setBusy(false);}}
 }
 async function send(raw: string) {
  const message=raw.trim();
  if(!session||session.state!=="ACTIVE"||!message||sending.current)return;
  if(message.length>2000){setNotice("Сообщение слишком длинное (не более 2000 символов).");return;}
  const epoch=ownerEpoch.current;sending.current=true;setBusy(true);setNotice("");setDraft("");
  setMessages(prev=>[...prev,{side:"user",text:message}]);
  try {
   const response=await fetch(`/v1/avatar-sessions/${encodeURIComponent(session.session_id)}/turns`,{
    method:"POST",credentials:"same-origin",cache:"no-store",headers:{"Content-Type":"application/json"},body:JSON.stringify({message})
   });
   const data=await response.json();
   if(!response.ok||data.source!=="MODEL_GENERATED"||typeof data.reply!=="string"||!data.reply.trim()) {
    throw Error(data.message_safe||"ИИ-провайдер не ответил. Ответ не подменён заглушкой.");
   }
   if(epoch!==ownerEpoch.current)return;
   setMessages(prev=>[...prev,{side:"assistant",text:data.reply}]);
   if(session.mode==="VOICE"&&"speechSynthesis" in window){
    window.speechSynthesis.cancel();
    const utterance=new SpeechSynthesisUtterance(data.reply);
    utterance.lang=session.language||"ru-RU";utterance.rate=0.95;
    window.speechSynthesis.speak(utterance);
   }
  }catch(error){if(epoch===ownerEpoch.current)setNotice(error instanceof Error?error.message:"Провайдер недоступен — ответа нет.");}
  finally{if(epoch===ownerEpoch.current){sending.current=false;setBusy(false);}}
 }
 function speakInput() {
  if(!session||session.mode!=="VOICE"||busy)return;
  const w=window as SpeechWindow;
  const Ctor=w.SpeechRecognition||w.webkitSpeechRecognition;
  if(!Ctor){setNotice("Распознавание речи не поддерживается браузером. Можно написать текст.");return;}
  try{
   recognition.current?.stop();
   const rec=new Ctor();recognition.current=rec;rec.lang=session.language||"ru-RU";
   rec.onresult=(event)=>{const words=event.results[0]?.[0]?.transcript;if(words)void send(words);};
   rec.onerror=()=>setNotice("Микрофон или распознавание речи недоступны. Введите сообщение текстом.");
   rec.start();
  }catch{setNotice("Не удалось включить микрофон. Введите сообщение текстом.");}
 }
 async function act(action:"END"|"HUMAN_HANDOFF"|"SAFETY_ESCALATE") {
  if(!session||busy)return;
  const epoch=ownerEpoch.current;setBusy(true);
  try{
   const response=await fetch(`/v1/avatar-sessions/${encodeURIComponent(session.session_id)}/actions`,{
    method:"POST",credentials:"same-origin",headers:{"Content-Type":"application/json"},body:JSON.stringify({action})
   });
   const data=await response.json();
   if(epoch!==ownerEpoch.current)return;
   if(!response.ok)throw Error(data.message_safe||"Действие не выполнено");
   if(!data.session||data.session.state==="ACTIVE")throw Error("Сервер не подтвердил завершение разговора.");
   // An uncertain provider Close must not immediately permit a second lease.
   setSession(action==="END"&&data.provider_close==="CONFIRMED"?null:data.session as Session);
   if(action==="END"&&data.provider_close==="CONFIRMED"&&catalog?.admission?.package_required){setCatalog(null);setRefresh(x=>x+1);}
   clearPrivate();
   if(data.provider_close==="DELIVERY_UNCERTAIN")setNotice("Локальная сессия заблокирована; внешнее удаление ещё не подтверждено.");
   else if(action==="HUMAN_HANDOFF")setNotice("Аватар отключён. Для разговора с человеком создайте отдельный запрос. Переписка не передаётся.");
   else if(action==="SAFETY_ESCALATE")setNotice(safetyNotice);
   else setNotice("Разговор завершён. Временный текст удалён из этого интерфейса.");
  }catch(error){if(epoch===ownerEpoch.current)setNotice(error instanceof Error?error.message:"Не удалось завершить действие");}
  finally{if(epoch===ownerEpoch.current)setBusy(false);}
 }
 return <section aria-label="AI-аватар" style={{display:"grid",gap:"1rem",marginTop:"2rem"}}>
  <p><strong>Это ИИ, не человек.</strong> Он не диагностирует и не лечит. Текст беседы хранится только во временной памяти страницы и провайдера, но не в профиле APGIC.</p>
  {notice&&<p role="status" aria-live="polite">{notice}</p>}
  {!session&&<>
   {!catalog?<p>Загружаем персонажей…</p>:!catalog.available?<p>Нет подключённого и проверенного провайдера. Можно воспользоваться обычным подбором специалиста.</p>:<>
    <label htmlFor="persona-choice">Персонаж</label>
    <select disabled={busy||Boolean(attempt)} id="persona-choice" value={personaId} onChange={e=>{setPersonaId(e.target.value);const p=catalog.personas.find(x=>x.id===e.target.value);if(p)setMode(p.supports_text?"TEXT":p.supports_voice?"VOICE":"VIDEO");}}>
     {catalog.personas.map(p=><option key={p.id} value={p.id}>{p.label} — {p.language}</option>)}
    </select>
    <label htmlFor="persona-purpose">Цель общения</label>
    <select disabled={busy||Boolean(attempt)} id="persona-purpose" value={purpose} onChange={e=>setPurpose(e.target.value)}>
     <option value="LISTEN">Выговориться</option><option value="ORGANIZE_THOUGHTS">Упорядочить мысли</option>
     <option value="PREPARE_HUMAN">Подготовиться к беседе с человеком</option><option value="WAIT_FOR_HUMAN">Скоротать ожидание</option><option value="NAVIGATE">Найти варианты помощи</option>
    </select>
    <label htmlFor="persona-mode">Режим</label>
    <select disabled={busy||Boolean(attempt)} id="persona-mode" value={mode} onChange={e=>setMode(e.target.value)}>
     {selected?.supports_text&&<option value="TEXT">Текстовый разговор</option>}
     {selected?.supports_voice&&<option value="VOICE">Голосовой разговор (браузер)</option>}
     {selected?.supports_video&&<option value="VIDEO">Видеоперсонаж (внешний транспорт)</option>}
    </select>
    <label htmlFor="persona-style">Манера общения</label>
    <select disabled={busy||Boolean(attempt)} id="persona-style" value={style} onChange={e=>setStyle(e.target.value)}>
     <option value="CALM">Спокойная</option><option value="NEUTRAL">Нейтральная</option><option value="WARM">Тёплая</option><option value="BUSINESS">Деловая</option>
    </select>
    {catalog.admission?.package_required&&<p>Доступно подтверждённых ИИ-сессий: {catalog.admission.available_units}. Начало нового разговора использует одну сессию. При неполученном ответе повторное подтверждение не расходует ещё одну.</p>}
    <button type="button" className="button-link primary-action" onClick={start} disabled={busy||statusPending||!selected||!catalog.admission||(catalog.admission.package_required&&(!catalog.admission.identity_id||(!attempt&&catalog.admission.available_units<1)))}>{attempt?"Проверить начатую сессию":catalog.admission?.package_required?"Начать и использовать 1 ИИ-сессию":"Начать разговор"}</button>
   </>}
  </>}
  {session&&<div style={{display:"grid",gap:"1rem"}}>
   <p>Состояние: <strong>{session.state}</strong>. Режим: {session.mode}. ИИ-персонаж.</p>
   {session.mode==="VOICE"&&<p>При нажатии «Говорить в микрофон» запись может обрабатываться сервисом распознавания речи вашего браузера. APGIC не получает исходное аудио; для полной приватности используйте текстовый ввод.</p>}
   {session.state==="ACTIVE"&&transport?.launch_url&&<a href={transport.launch_url} target="_blank" rel="noopener noreferrer">Открыть внешний видеотранспорт</a>}
   {session.state==="ACTIVE"&&(!transport?.launch_url||session.mode!=="VIDEO")&&<>
    <div role="log" aria-live="polite" aria-label="Временная переписка" style={{display:"grid",gap:"0.6rem",padding:"0.75rem",border:"1px solid #bbb",borderRadius:8,maxHeight:360,overflowY:"auto"}}>
     {messages.length===0?<p>Напишите или произнесите первую фразу.</p>:messages.map((m,i)=><p key={i}><strong>{m.side==="user"?"Вы":"ИИ-персонаж"}:</strong> {m.text}</p>)}
    </div>
    <label htmlFor="avatar-message">Ваше сообщение</label>
    <textarea id="avatar-message" maxLength={2000} value={draft} onChange={e=>setDraft(e.target.value)} disabled={busy} rows={3}/>
    <button type="button" disabled={busy||!draft.trim()} onClick={()=>void send(draft)}>Отправить ИИ</button>
    {session.mode==="VOICE"&&<button type="button" disabled={busy||!voiceAvailable} onClick={speakInput}>Говорить в микрофон</button>}
    {session.mode==="VOICE"&&!voiceAvailable&&<p>Браузер не поддерживает распознавание речи; текстовый ввод остаётся доступен.</p>}
   </>}
   {session.state==="ACTIVE"&&<>
    <button type="button" disabled={busy} onClick={()=>void act("HUMAN_HANDOFF")}>Перейти к человеку и отключить ИИ</button>
    <button type="button" disabled={busy} onClick={()=>void act("SAFETY_ESCALATE")}>Нужна срочная помощь — отключить ИИ</button>
    <button type="button" disabled={busy} onClick={()=>void act("END")}>Завершить и очистить разговор</button>
   </>}
   <a href="/#start">Подобрать живого специалиста независимо от ИИ</a>
  </div>}
  <a href="/#start">Не использовать ИИ — перейти к специалистам</a>
  <p>{safetyNotice}</p>
 </section>;
}
