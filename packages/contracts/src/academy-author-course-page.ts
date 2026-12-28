const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
export type AuthorCourseIdentity={id:string;version_id:string;author_id?:string};
export type AuthorCoursePage<T>={identity_id?:string;courses:T[];next_cursor?:string};

export function academyAuthorCoursePagePath(after="",selected=""){
 if((after&&!uuid.test(after))||(selected&&!uuid.test(selected))||(after&&selected))throw Error("Некорректная страница авторских курсов.");
 return "/v1/academy/my-courses"+(after?"?after="+encodeURIComponent(after):selected?"?selected="+encodeURIComponent(selected):"");
}
export function requireAcademyAuthorCoursePage<T extends AuthorCourseIdentity>(value:unknown,expected?:string,selected?:string):AuthorCoursePage<T>{
 const fail=()=>Object.assign(Error("Владелец и версия авторского курса не подтверждены."),{status:403});
 if(!value||typeof value!=="object")throw fail();
 const page=value as AuthorCoursePage<T>;
 if(!Array.isArray(page.courses)||page.courses.length>100)throw fail();
 // Compatibility with a preceding server release: only its existing initial
 // list may be shown. It never authorizes continuation or exact readback.
 if(page.identity_id===undefined){
  if(expected||selected||page.next_cursor!==undefined)throw fail();
  return page;
 }
 if(!uuid.test(page.identity_id)||(expected&&page.identity_id!==expected))throw fail();
 const seen=new Set<string>();
 for(const c of page.courses){
  if(!c||typeof c.id!=="string"||!uuid.test(c.id)||seen.has(c.id)||c.author_id!==page.identity_id||
     typeof c.version_id!=="string"||(c.version_id!==""&&!uuid.test(c.version_id)))throw fail();
  seen.add(c.id);
 }
 if(selected&&(page.next_cursor!==undefined||page.courses.length!==1||page.courses[0].id!==selected))throw fail();
 if(page.next_cursor!==undefined&&(page.courses.length!==100||page.next_cursor!==page.courses.at(-1)?.id))throw fail();
 return page;
}
