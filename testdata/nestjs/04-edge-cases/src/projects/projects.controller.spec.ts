import { Controller, Get } from '@nestjs/common';

@Controller('ignored-spec')
export class ProjectsControllerSpec {
  @Get('should-not-appear')
  fakeEndpoint() {
    return {};
  }
}
