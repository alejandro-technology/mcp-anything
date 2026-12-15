import { OmitType, PartialType, PickType } from '@nestjs/mapped-types';
import { CreateUserDto } from './create-user.dto';

export class UpdateUserDto extends PartialType(CreateUserDto) {}

export class PublicUserDto extends PickType(CreateUserDto, [
  'name',
  'email',
  'role',
] as const) {}

export class RegisterUserDto extends OmitType(CreateUserDto, [
  'role',
] as const) {}
