CREATE TABLE IF NOT EXISTS page_passages (
    page_id INTEGER PRIMARY KEY REFERENCES saved_pages(id) ON DELETE CASCADE,
    payload_json TEXT NOT NULL
);

INSERT INTO page_passages VALUES(1,'{"truncated":false,"items":[{"order":1,"kind":"p","text":"The handbook introduces the complete application process and provides a link to the guide.","sha256":"02f5f07c6efd12aca5af93d7cf646339e068f3d5a3764d8a7dbff4cdaca44802","locale":"en"}]}');
INSERT INTO page_passages VALUES(2,'{"truncated":false,"items":[{"order":1,"kind":"p","text":"The guide describes how to install the application and verify that the first setup succeeded.","sha256":"9d3a77e78f2df8eccc5dbeb3f55a109165cf21dec0ecdc36ed44f76ae074ba3d","locale":"en"}]}');
