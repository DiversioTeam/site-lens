-- Fixed, synthetic observations. No crawl or wall clock is involved.
INSERT INTO projects(id,slug,name,created_at,updated_at) VALUES(1,'handbook','Example handbook','2025-06-15 10:58:00','2025-06-15 10:58:00');
INSERT INTO sites(id,project_id,base_url,base_domain,created_at) VALUES(1,1,'https://example.org/','example.org','2025-06-15 10:59:00');
INSERT INTO runs(id,site_id,state,config_json,discovered,scheduled,attempted,saved_pages,depth_reached,created_at,started_at,completed_at)
VALUES(1,1,'completed','{}',2,2,2,2,1,'2025-06-15 11:00:00','2025-06-15 11:00:01','2025-06-15 11:00:05');
INSERT INTO url_attempts(id,run_id,raw_url,normalized_url,status_code,content_type,response_time_ms,fetched_at)
VALUES(1,1,'https://example.org/','https://example.org/',200,'text/html',26,'2025-06-15 11:00:02'),
      (2,1,'https://example.org/guide/','https://example.org/guide/',200,'text/html',18,'2025-06-15 11:00:04');
INSERT INTO links(id,run_id,source_url,target_url,anchor_text,is_internal,placement)
VALUES(1,1,'https://example.org/','https://example.org/guide/','Open the guide',1,'body');
INSERT INTO saved_pages(id,run_id,raw_url,normalized_url,status_code,content_type,title,h1,h2,word_count,lang,internal_links_count,text_hash,main_text,depth,saved_at)
VALUES(1,1,'https://example.org/','https://example.org/',200,'text/html','Example handbook','Handbook','Legacy single heading',14,'en',1,'02f5f07c6efd12aca5af93d7cf646339e068f3d5a3764d8a7dbff4cdaca44802','The handbook introduces the complete application process and provides a link to the guide.',0,'2025-06-15 11:00:04');
INSERT INTO saved_pages(id,run_id,raw_url,normalized_url,status_code,content_type,title,h1,h2,word_count,lang,internal_links_count,text_hash,main_text,depth,saved_at)
VALUES(2,1,'https://example.org/guide/','https://example.org/guide/',200,'text/html','','Guide','["Preparation","Verification"]',15,'en',0,'9d3a77e78f2df8eccc5dbeb3f55a109165cf21dec0ecdc36ed44f76ae074ba3d','The guide describes how to install the application and verify that the first setup succeeded.',1,'2025-06-15 11:00:04');
INSERT INTO issues(id,run_id,page_id,url,severity,category,issue_code,issue_title,details,rule_version,detected_at)
VALUES(1,1,2,'https://example.org/guide/','warning','SEO','missing_title','Missing title','No title in the captured document','extraction-issues-v11','2025-06-15 11:00:05');
