import {
  Body,
  Controller,
  Delete,
  Get,
  Headers,
  Param,
  Patch,
  Post,
  Query,
} from '@nestjs/common';
import { CreateUserDto } from './create-user.dto';
import {
  PublicUserDto,
  RegisterUserDto,
  UpdateUserDto,
} from './update-user.dto';
import { UserRole } from './user-role.enum';

@Controller('users')
export class UsersController {
  @Get()
  findAll(@Query('role') role?: UserRole): PublicUserDto[] {
    return [];
  }

  @Get(':id')
  findOne(@Param('id') id: string): PublicUserDto {
    return { name: id, email: '', role: UserRole.VIEWER };
  }

  @Post()
  create(@Body() dto: CreateUserDto): PublicUserDto {
    return { name: dto.name, email: dto.email, role: dto.role };
  }

  @Post('register')
  register(
    @Body() dto: RegisterUserDto,
    @Headers('x-request-id') requestId?: string,
  ): PublicUserDto {
    return {
      name: requestId ?? dto.name,
      email: dto.email,
      role: UserRole.VIEWER,
    };
  }

  @Patch(':id')
  update(@Param('id') id: string, @Body() dto: UpdateUserDto): PublicUserDto {
    return { name: dto.name ?? id, email: dto.email ?? '', role: UserRole.VIEWER };
  }

  @Delete(':id')
  remove(@Param('id') id: string): void {
    void id;
  }
}
