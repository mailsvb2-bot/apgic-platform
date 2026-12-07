"use client";

import {useEffect,useRef,useState,type FormEvent} from "react";

type Mode="login"|"register"|"reset"|"confirm"|"new-password";
export function EmailAccount(){
 const [mode,setMode]=useState<Mode>("login");
 const [email,setEmail]=useState("");
 const [password,setPassword]=useState("");
 const [repeat,setRepeat]=useState("");
 const [code,setCode]=useState("");
 const [token,setToken]=useState("");
 const [notice,setNotice]=useState("");
 const [busy,setBusy]=useState(false);
 const locked=useRef(false);
 useEffect(()=>{
  const match=window.location.hash.match(/^#(register|reset)=([A-Za-z0-9_-]{43})$/);
  if(match){setToken(match[2]);setMode(match[1]==="register"?"confirm":"new-password");window.history.replaceState(null,"",window.location.pathname+window.location.search);}
 },[]);
 async function request(path:string,body:object){
  const res=await fetch("/v1/account/email/"+path,{method:"POST",credentials:"same-origin",cache:"no-store",headers:{"Content-Type":"application/json"},body:JSON.stringify(body)});
  if(!res.ok)throw new Error(res.status===429?"Слишком много попыток.":res.status===409?"На устройстве уже есть другой аккаунт. Сохраните доступ к нему перед переключением.":"Не удалось выполнить запрос. Проверьте данные или повторите позже.");
 }
 function change(next:Mode){setMode(next);setPassword("");setRepeat("");setCode("");setNotice("");}
 async function submit(event:FormEvent){
  event.preventDefault();if(locked.current)return;
  if((mode==="register"||mode==="new-password")&&(password.length<12||password!==repeat)){setNotice("Пароли должны совпадать и содержать не менее 12 символов.");return;}
  locked.current=true;setBusy(true);setNotice("");
  try{
   if(mode==="login"){await request("login",{email,password,code});window.location.assign("/");}
   else if(mode==="register"||mode==="reset"){await request(mode,{email,password:mode==="register"?password:""});setNotice("Если запрос допустим, на указанный email будет отправлена ссылка. Для привязки старого аккаунта откройте её в том же браузере.");}
   else{await request("complete",{token,password:mode==="new-password"?password:""});setToken("");change("login");setNotice("Подтверждение завершено. Войдите по email и паролю.");}
  }catch(e){setNotice(e instanceof Error?e.message:"Ошибка запроса.");}
  finally{setPassword("");setRepeat("");setCode("");setBusy(false);locked.current=false;}
 }
 async function logout(){
  if(locked.current)return;locked.current=true;setBusy(true);
  try{await request("logout",{});window.location.reload();}
  catch(e){setNotice(e instanceof Error?e.message:"Выход недоступен.");}
  finally{setBusy(false);locked.current=false;}
 }
 return <section className="panel" aria-label="Вход и регистрация">
 <h2>{({login:"Вход",register:"Регистрация или привязка email",reset:"Восстановление пароля",confirm:"Подтверждение email","new-password":"Новый пароль"})[mode]}</h2>
 <form onSubmit={submit}>
 {["login","register","reset"].includes(mode)&&<label>Email <input type="email" autoComplete="email" required maxLength={254} value={email} onChange={e=>setEmail(e.target.value)} disabled={busy}/></label>}
 {["login","register","new-password"].includes(mode)&&<label>Пароль <input type="password" autoComplete={mode==="login"?"current-password":"new-password"} required maxLength={256} minLength={mode==="login"?1:12} value={password} onChange={e=>setPassword(e.target.value)} disabled={busy}/></label>}
 {["register","new-password"].includes(mode)&&<label>Повторите пароль <input type="password" autoComplete="new-password" required value={repeat} onChange={e=>setRepeat(e.target.value)} disabled={busy}/></label>}
 {mode==="login"&&<label>Код администратора (если назначен) <input inputMode="numeric" autoComplete="one-time-code" maxLength={6} value={code} onChange={e=>setCode(e.target.value.replace(/[^0-9]/g,""))} disabled={busy}/></label>}
 <button type="submit" disabled={busy}>{mode==="login"?"Войти":mode==="register"||mode==="reset"?"Отправить письмо":"Подтвердить"}</button>
 </form>
 <div><button disabled={busy} onClick={()=>change("login")}>Вход</button><button disabled={busy} onClick={()=>change("register")}>Регистрация</button><button disabled={busy} onClick={()=>change("reset")}>Забыли пароль?</button><button disabled={busy} onClick={()=>void logout()}>Выйти</button></div>
 <p role="status">{notice}</p>
 </section>;
}
