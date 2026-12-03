import hashlib
from contextlib import asynccontextmanager
from typing import Optional

from fastapi import FastAPI, HTTPException, status
from pydantic import BaseModel, Field

from app.database import (
    AWS_REGION,
    DB_BACKEND,
    DB_PATH,
    DYNAMODB_TABLE,
    DuplicateEmailError,
    count_users,
    create_user as db_create_user,
    delete_user as db_delete_user,
    get_user as db_get_user,
    init_db,
    list_users as db_list_users,
    update_user as db_update_user,
)


@asynccontextmanager
async def lifespan(_: FastAPI):
    init_db()
    yield


app = FastAPI(title="Users API", version="2.0.0", lifespan=lifespan)


class UserCreate(BaseModel):
    name: str = Field(..., min_length=2)
    email: str = Field(..., min_length=4)
    password: str = Field(..., min_length=4)
    role: str = Field(default="user")


class UserUpdate(BaseModel):
    name: Optional[str] = Field(default=None, min_length=2)
    email: Optional[str] = Field(default=None, min_length=4)
    password: Optional[str] = Field(default=None, min_length=4)
    role: Optional[str] = None


def hash_password(raw_password: str) -> str:
    return hashlib.sha256(f"users_api_salt::{raw_password}".encode("utf-8")).hexdigest()


@app.get("/health")
def health():
    records = count_users()
    return {
        "service": "users-api",
        "language": "Python / FastAPI",
        "status": "UP",
        "backend": DB_BACKEND,
        "database": DYNAMODB_TABLE if DB_BACKEND == "dynamodb" else DB_PATH,
        "region": AWS_REGION if DB_BACKEND == "dynamodb" else "local",
        "records": records,
    }


@app.post("/users", status_code=status.HTTP_201_CREATED)
def create_user(payload: UserCreate):
    try:
        created = db_create_user(
            name=payload.name.strip(),
            email=payload.email.strip().lower(),
            password_hash=hash_password(payload.password),
            role=payload.role.strip(),
        )
        return {"message": "Usuario registrado correctamente", "data": created}
    except DuplicateEmailError as exc:
        raise HTTPException(status_code=409, detail=str(exc))


@app.get("/users")
def list_users():
    users = db_list_users()
    return {"total": len(users), "data": users}


@app.get("/users/{user_id}")
def get_user(user_id: str):
    user = db_get_user(user_id)
    if not user:
        raise HTTPException(status_code=404, detail=f"Usuario con ID {user_id} no encontrado")
    return {"data": user}


@app.put("/users/{user_id}")
def update_user(user_id: str, payload: UserUpdate):
    try:
        updated = db_update_user(
            user_id=user_id,
            name=payload.name.strip() if payload.name is not None else None,
            email=payload.email.strip().lower() if payload.email is not None else None,
            password_hash=hash_password(payload.password) if payload.password is not None else None,
            role=payload.role.strip() if payload.role is not None else None,
        )
    except DuplicateEmailError as exc:
        raise HTTPException(status_code=409, detail=str(exc))

    if not updated:
        raise HTTPException(status_code=404, detail=f"Usuario con ID {user_id} no encontrado")
    return {"message": "Usuario actualizado correctamente", "data": updated}


@app.delete("/users/{user_id}")
def delete_user(user_id: str):
    if not db_delete_user(user_id):
        raise HTTPException(status_code=404, detail=f"Usuario con ID {user_id} no encontrado")
    return {"message": f"Usuario {user_id} eliminado correctamente", "deleted_id": user_id}
